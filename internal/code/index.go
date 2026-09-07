package code

import (
	"context"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// The indexer.
//
// It reads a repository at one commit and produces the symbol index, the
// relation graph, the route map and the static findings. Two modes, and the
// second is the one that matters: re-indexing a monorepo per incident is how
// this feature gets disabled by whoever runs the platform, so an incremental
// run parses only what the commit range actually changed.
//
// Files are read through Git at a resolved commit rather than off the working
// tree. A working tree can be dirty, half-checked-out or mid-rebase; a commit
// cannot, and every fact this package stores is stamped with the commit it was
// derived from so a stale index is visible rather than merely wrong.

// IndexMode is how much of the repository a run covered.
type IndexMode string

const (
	ModeFull        IndexMode = "full"
	ModeIncremental IndexMode = "incremental"
)

// Index is one run's output.
type Index struct {
	RepositoryID int64     `json:"repository_id"`
	Commit       string    `json:"commit"`
	Mode         IndexMode `json:"mode"`
	// PreviousCommit is what an incremental run diffed against. Empty on a
	// full run.
	PreviousCommit string `json:"previous_commit,omitempty"`

	Symbols   []Symbol   `json:"symbols"`
	Relations []Relation `json:"relations"`
	Routes    []Route    `json:"routes"`
	Findings  []Finding  `json:"findings"`
	// Budgets are the timeout budgets the source states at its outbound calls.
	// They are kept out of Findings because they are not defects: a configured
	// timeout is correct code, and the number is only evidence once a
	// dependency's measured p99 is put beside it.
	Budgets   []TimeoutBudget `json:"budgets,omitempty"`
	Languages []string        `json:"languages"`

	// Files is what this run parsed, and RemovedFiles what the range deleted.
	// A store applying an incremental run replaces the first set and deletes
	// the second, and touches nothing else.
	Files        []string `json:"files"`
	RemovedFiles []string `json:"removed_files,omitempty"`

	FilesSkipped int           `json:"files_skipped"`
	Errors       []string      `json:"errors,omitempty"`
	StartedAt    time.Time     `json:"started_at"`
	Duration     time.Duration `json:"duration_ns"`
}

// Indexer walks a repository and parses it.
type Indexer struct {
	Git   Git
	Rules RuleConfig
	// MaxFileBytes skips generated monsters. A 4MB single-line bundle costs
	// more to scan than every real source file in the repository together, and
	// has never once been the answer to an incident.
	MaxFileBytes int
	// MaxFiles bounds a full run. Zero means unbounded.
	MaxFiles int
	// Workers is how many files are read and parsed at once.
	//
	// Parsing is the whole cost of a run — reading a blob out of Git, building
	// a syntax tree, walking it, running every rule over the result — and all
	// of it is per-file and independent. One goroutine per core is the
	// difference between indexing a monorepo in a minute and in eight.
	//
	// Zero means the default below. The output does not depend on this number:
	// results are merged in the order the files were listed, so two runs of
	// the same commit with different worker counts produce identical indexes.
	Workers int
}

// defaultWorkers is how many files are parsed at once when nothing says.
//
// Capped rather than simply NumCPU: the indexer shares its process with the
// API and the investigation worker, and a full run of a monorepo that pins
// every core is a full run that makes the console it was launched from
// unresponsive.
func defaultWorkers() int {
	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	if workers < 1 {
		workers = 1
	}
	return workers
}

// parsedFile is one file's outcome, kept with its position so the merge is in
// the order the repository was listed rather than the order the workers
// happened to finish.
type parsedFile struct {
	file     string
	facts    FileFacts
	findings []Finding
	err      error
	// skipped marks a file that was read but not indexed: unreadable, or
	// larger than the size bound.
	skipped bool
}

// parseFiles reads and parses every candidate, Workers at a time.
//
// This is the seam the single-node ceiling has to move through. Today the pool
// is goroutines in this process; a distributed indexer replaces this one
// function with a dispatch to workers elsewhere, and everything above it —
// the merge, the ordering, the incremental contract — is unchanged.
func (ix *Indexer) parseFiles(ctx context.Context, commit string, files []string, rules RuleConfig) ([]parsedFile, error) {
	results := make([]parsedFile, len(files))
	workers := ix.Workers
	if workers <= 0 {
		workers = defaultWorkers()
	}
	if workers > len(files) {
		workers = len(files)
	}
	if workers <= 1 {
		for i, file := range files {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			results[i] = ix.parseOne(ctx, commit, file, rules)
		}
		return results, nil
	}

	positions := make(chan int)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for position := range positions {
				if ctx.Err() != nil {
					return
				}
				results[position] = ix.parseOne(ctx, commit, files[position], rules)
			}
		}()
	}
	for i := range files {
		if ctx.Err() != nil {
			break
		}
		positions <- i
	}
	close(positions)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

// parseOne reads a file at a commit and parses it. It never returns an error
// that ends the run: a file that cannot be read or parsed is one file's worth
// of missing facts.
func (ix *Indexer) parseOne(ctx context.Context, commit, file string, rules RuleConfig) parsedFile {
	src, err := ix.Git.ReadFile(ctx, commit, file)
	if err != nil {
		// A file listed in the tree that cannot be read is a symlink, a
		// submodule or a deleted path in a race. None is fatal to the run.
		return parsedFile{file: file, skipped: true}
	}
	if ix.MaxFileBytes > 0 && len(src) > ix.MaxFileBytes {
		return parsedFile{file: file, skipped: true}
	}
	facts, err := Parse(file, src)
	if err != nil {
		return parsedFile{file: file, err: err}
	}
	return parsedFile{file: file, facts: facts, findings: Analyze(facts, rules)}
}

// NewIndexer returns an indexer with the shipped defaults.
func NewIndexer(git Git) *Indexer {
	return &Indexer{Git: git, Rules: DefaultRuleConfig(), MaxFileBytes: 512 * 1024}
}

// Index parses a repository at its current head.
//
// previousCommit selects the mode: empty (or unusable) means a full run, and
// anything else means the diff since that commit. An unusable previous commit
// — a force push, a shallow clone, a rewritten history — falls back to a full
// run rather than failing, because a stale index that cannot be repaired is
// worse than one expensive run.
func (ix *Indexer) Index(ctx context.Context, repo Repository, previousCommit string) (Index, error) {
	if ix.Git == nil {
		return Index{}, fmt.Errorf("indexer has no git access")
	}
	started := time.Now()
	head, err := ix.Git.Resolve(ctx, repo.DefaultBranch)
	if err != nil {
		// A repository checked out at a detached head or a differently named
		// default branch still has a HEAD, and indexing that is far more
		// useful than refusing.
		head, err = ix.Git.Resolve(ctx, "HEAD")
		if err != nil {
			return Index{}, fmt.Errorf("resolve head: %w", err)
		}
	}

	index := Index{
		RepositoryID: repo.ID, Commit: head, Mode: ModeFull,
		StartedAt: started, Symbols: []Symbol{}, Relations: []Relation{},
		Routes: []Route{}, Findings: []Finding{}, Budgets: []TimeoutBudget{},
		Files: []string{},
	}

	var files []string
	if previousCommit != "" && previousCommit != head {
		changed, err := ix.Git.ChangedFiles(ctx, previousCommit, head)
		if err == nil {
			index.Mode = ModeIncremental
			index.PreviousCommit = previousCommit
			for _, change := range changed {
				if change.Status == "D" {
					index.RemovedFiles = append(index.RemovedFiles, change.Path)
					continue
				}
				if change.OldPath != "" {
					// A rename deletes the old path's facts and reparses the
					// new one; leaving the old symbols behind would leave the
					// call graph pointing at a file that no longer exists.
					index.RemovedFiles = append(index.RemovedFiles, change.OldPath)
				}
				files = append(files, change.Path)
			}
		}
	}
	if index.Mode == ModeFull {
		listed, err := ix.Git.ListFiles(ctx, head)
		if err != nil {
			return Index{}, fmt.Errorf("list files: %w", err)
		}
		files = listed
	}

	rules := ix.Rules
	if rules.Rules == nil {
		rules = DefaultRuleConfig()
	}

	// Which files this run will parse, decided before any of them is read.
	//
	// The bound is applied here rather than inside the loop because the loop
	// no longer runs in one goroutine: "the first MaxFiles indexable files" is
	// an answer that must not depend on which worker finished first.
	candidates := make([]string, 0, len(files))
	for _, file := range files {
		if !Indexable(file) {
			index.FilesSkipped++
			continue
		}
		if ix.MaxFiles > 0 && len(candidates) >= ix.MaxFiles {
			index.FilesSkipped++
			continue
		}
		candidates = append(candidates, file)
	}

	parsedFiles, err := ix.parseFiles(ctx, head, candidates, rules)
	if err != nil {
		return index, err
	}

	languages := map[Language]int{}
	for _, parsed := range parsedFiles {
		if parsed.err != nil {
			// A parse failure is one file's worth of missing facts, not a
			// failed index. It is recorded so a repository that stops being
			// understood is visible.
			index.Errors = append(index.Errors, fmt.Sprintf("%s: %v", parsed.file, parsed.err))
			index.FilesSkipped++
			continue
		}
		if parsed.skipped {
			index.FilesSkipped++
			continue
		}
		languages[parsed.facts.Language]++
		index.Files = append(index.Files, parsed.file)
		index.Symbols = append(index.Symbols, parsed.facts.Symbols...)
		index.Relations = append(index.Relations, parsed.facts.Relations()...)
		index.Routes = append(index.Routes, parsed.facts.Routes...)
		index.Findings = append(index.Findings, parsed.findings...)
		index.Budgets = append(index.Budgets, parsed.facts.Budgets()...)
	}

	index.Languages = rankLanguages(languages)
	index.Duration = time.Since(started)
	sort.SliceStable(index.Symbols, func(i, j int) bool {
		if index.Symbols[i].File != index.Symbols[j].File {
			return index.Symbols[i].File < index.Symbols[j].File
		}
		return index.Symbols[i].StartLine < index.Symbols[j].StartLine
	})
	return index, nil
}

func rankLanguages(counts map[Language]int) []string {
	type entry struct {
		lang  Language
		count int
	}
	entries := make([]entry, 0, len(counts))
	for lang, count := range counts {
		if lang == LangUnknown {
			continue
		}
		entries = append(entries, entry{lang, count})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].count != entries[j].count {
			return entries[i].count > entries[j].count
		}
		return entries[i].lang < entries[j].lang
	})
	out := make([]string, 0, len(entries))
	for _, item := range entries {
		out = append(out, string(item.lang))
	}
	return out
}

// Lookup is the read side of an index: the queries the runtime mapping, the
// endpoint mapping and the console all make against a parsed repository.
//
// It is built from an Index in memory. A store-backed implementation answers
// the same questions with SQL; keeping the shape here means the mapping logic
// is written once and tested without a database.
type Lookup struct {
	symbols  []Symbol
	byFile   map[string][]Symbol
	byName   map[string][]Symbol
	routes   []Route
	callers  map[string][]Relation
	callees  map[string][]Relation
	findings map[string][]Finding
	budgets  []TimeoutBudget
}

// NewLookup indexes one run's output for querying.
func NewLookup(index Index) *Lookup {
	lookup := &Lookup{
		symbols:  index.Symbols,
		byFile:   map[string][]Symbol{},
		byName:   map[string][]Symbol{},
		routes:   index.Routes,
		callers:  map[string][]Relation{},
		callees:  map[string][]Relation{},
		findings: map[string][]Finding{},
		budgets:  index.Budgets,
	}
	for _, symbol := range index.Symbols {
		lookup.byFile[symbol.File] = append(lookup.byFile[symbol.File], symbol)
		lookup.byName[symbol.Name] = append(lookup.byName[symbol.Name], symbol)
		if qualified := symbol.Qualified(); qualified != symbol.Name {
			lookup.byName[qualified] = append(lookup.byName[qualified], symbol)
		}
	}
	for _, relation := range index.Relations {
		if relation.Type != RelationCalls {
			continue
		}
		lookup.callees[relation.From] = append(lookup.callees[relation.From], relation)
		lookup.callers[relation.To] = append(lookup.callers[relation.To], relation)
		// Also index the callee under its bare name. A call is written
		// `client.Charge` and the declaration is `Charge`, so "who calls this
		// function" has to be answerable from the declaration's own name.
		if base := baseName(relation.To); base != relation.To {
			lookup.callers[base] = append(lookup.callers[base], relation)
		}
	}
	for _, finding := range index.Findings {
		key := locationKey(finding.File, finding.Line)
		lookup.findings[key] = append(lookup.findings[key], finding)
	}
	return lookup
}

// baseName is the last identifier of a dotted or qualified name.
func baseName(name string) string {
	if idx := strings.LastIndexAny(name, ".:$/"); idx >= 0 && idx+1 < len(name) {
		return name[idx+1:]
	}
	return name
}

func locationKey(file string, line int) string { return fmt.Sprintf("%s:%d", file, line) }

// SymbolAt resolves a file and line to the innermost symbol containing it.
func (l *Lookup) SymbolAt(file string, line int) (Symbol, bool) {
	best, found := Symbol{}, false
	for _, symbol := range l.byFile[file] {
		if !symbol.Contains(line) {
			continue
		}
		if !found || symbol.StartLine > best.StartLine {
			best, found = symbol, true
		}
	}
	return best, found
}

// SymbolsNamed returns every symbol with a name, qualified or bare. A stack
// frame gives one name and several files can define it, so the answer is a
// list and the caller ranks it.
func (l *Lookup) SymbolsNamed(name string) []Symbol {
	if symbols, ok := l.byName[name]; ok {
		return symbols
	}
	// A frame like `pay.(*Client).Charge` or `OrderService::create` carries
	// separators this index does not use. Fall back to the last identifier.
	if base := baseName(name); base != name {
		return l.byName[base]
	}
	return nil
}

// Route finds the registration for an HTTP method and path.
//
// An exact match first, then a match ignoring the method, then a match on the
// path's shape — `/orders/{id}` and `/orders/:id` are the same route written
// by two frameworks, and the runtime reports whichever the instrumentation
// produced.
func (l *Lookup) Route(method, path string) (Route, bool) {
	method = strings.ToUpper(strings.TrimSpace(method))
	normalized := routeShape(path)
	var fallback *Route
	for i, route := range l.routes {
		if routeShape(route.Path) != normalized {
			continue
		}
		if route.Method == method || route.Method == "*" || method == "" {
			return l.routes[i], true
		}
		if fallback == nil {
			fallback = &l.routes[i]
		}
	}
	if fallback != nil {
		return *fallback, true
	}
	return Route{}, false
}

// Routes returns every registration, for the endpoint map.
func (l *Lookup) Routes() []Route { return l.routes }

// Symbols returns every indexed symbol.
func (l *Lookup) Symbols() []Symbol { return l.symbols }

// FindingsAt returns the static findings at a location.
func (l *Lookup) FindingsAt(file string, line int) []Finding {
	return l.findings[locationKey(file, line)]
}

// CallPath walks the call graph down from a symbol, returning the chain the
// product spec's endpoint→code example draws: controller, service, client,
// and the file and line each lands in.
//
// Breadth-first with a visited set, depth-bounded. A call graph built from
// names alone has cycles in it — recursion, interfaces implemented by their
// own callers — and an unbounded walk over one is an infinite loop with a
// plausible explanation attached.
func (l *Lookup) CallPath(from string, maxDepth int) []Symbol {
	if maxDepth <= 0 {
		maxDepth = 6
	}
	chain := []Symbol{}
	visited := map[string]bool{from: true}
	current := from
	for depth := 0; depth < maxDepth; depth++ {
		next := Symbol{}
		found := false
		for _, relation := range l.callees[current] {
			if visited[relation.To] {
				continue
			}
			// Follow calls that land on symbols this repository defines. A
			// call to a standard-library function is a leaf, not a step.
			symbols := l.SymbolsNamed(relation.To)
			if len(symbols) == 0 {
				continue
			}
			visited[relation.To] = true
			next, found = symbols[0], true
			break
		}
		if !found {
			return chain
		}
		chain = append(chain, next)
		// Descend by the symbol's own qualified name rather than by the name
		// the caller used. `service.Load` and `Load` are the same function
		// seen from two files, and the graph is keyed by the declaration.
		current = next.Qualified()
		if visited[current] {
			return chain
		}
		visited[current] = true
	}
	return chain
}

// Callers returns the symbols that call a symbol. It is what turns "this
// function is slow" into "and these three endpoints reach it".
func (l *Lookup) Callers(symbol string) []Relation { return l.callers[symbol] }
