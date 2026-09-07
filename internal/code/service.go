package code

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// The service layer: what the API and the investigation pipeline call.
//
// It owns three things the packages below it deliberately do not: the store,
// the per-repository Git handle, and a cache of the parsed index. The cache is
// the reason this type exists at all — a runtime→code mapping is a dozen
// lookups against a symbol index, and rebuilding that index from SQL per
// lookup would put a database query inside a loop, which is a defect this very
// package has a rule for.

// Store is the persistence this service needs.
type Store interface {
	ListRepositories(ctx context.Context) ([]Repository, error)
	Repository(ctx context.Context, id int64) (Repository, error)
	RepositoryForService(ctx context.Context, service string) (Repository, error)
	CreateRepository(ctx context.Context, repo Repository) (Repository, error)
	DeleteRepository(ctx context.Context, id int64) error
	SetIndexingStatus(ctx context.Context, id int64, status IndexStatus, failure string) error
	ApplyIndex(ctx context.Context, index Index) error
	LoadIndex(ctx context.Context, repositoryID int64) (Index, error)
	ListFindings(ctx context.Context, filter FindingFilter) ([]Finding, error)
	SaveHotspots(ctx context.Context, repositoryID int64, service string, from, to time.Time, hotspots []Hotspot) error
	ListHotspots(ctx context.Context, repositoryID int64, limit int) ([]Hotspot, error)
}

// ErrNotConfigured is returned when a runtime signal has no repository behind
// it. It is a normal state, not a failure: most installations connect one
// repository and leave the rest of their services unmapped.
var ErrNotConfigured = errors.New("no repository is connected for this service")

// Service is the code intelligence entry point.
type Service struct {
	store Store
	// git builds a Git handle for a repository. Injected so tests do not need
	// working trees on disk.
	git   func(repo Repository) Git
	rules RuleConfig
	// runtime is the telemetry store behind the measured half of the phase.
	// Optional: an installation can connect a repository and read its index
	// with no telemetry attached, and the measured endpoints say so rather
	// than answering zero.
	runtime Runtime
	// queue is where an indexing run is handed off to, so a parse that takes
	// minutes does not happen on an HTTP request's goroutine. Optional: a
	// deployment without one indexes synchronously, which is what the tests
	// and the CLI do.
	queue Queue

	mu     sync.RWMutex
	cached map[int64]*cachedLookup
}

type cachedLookup struct {
	commit string
	lookup *Lookup
}

// NewService returns a service over a store, using the git CLI in each
// repository's local path.
func NewService(store Store) *Service {
	return &Service{
		store:  store,
		git:    func(repo Repository) Git { return NewCLI(repo.LocalPath) },
		rules:  DefaultRuleConfig(),
		cached: map[int64]*cachedLookup{},
	}
}

// WithGit replaces the Git factory. Used by tests and by any deployment that
// reaches repositories through something other than a local clone.
func (s *Service) WithGit(factory func(repo Repository) Git) *Service {
	s.git = factory
	return s
}

// WithRuntime attaches the telemetry store the measured endpoints read.
func (s *Service) WithRuntime(runtime Runtime) *Service {
	s.runtime = runtime
	return s
}

// Rules exposes the configured rule set, so a settings endpoint can read and
// override it.
func (s *Service) Rules() RuleConfig { return s.rules }

// ListRepositories returns every connected repository.
func (s *Service) ListRepositories(ctx context.Context) ([]Repository, error) {
	return s.store.ListRepositories(ctx)
}

// Repository reads one.
func (s *Service) Repository(ctx context.Context, id int64) (Repository, error) {
	return s.store.Repository(ctx, id)
}

// CreateRepository connects a repository. It does not index it: indexing a
// monorepo takes minutes, and a POST that blocks for minutes is a POST that
// times out somewhere in the middle and leaves nobody knowing what happened.
func (s *Service) CreateRepository(ctx context.Context, repo Repository) (Repository, error) {
	return s.store.CreateRepository(ctx, repo.Normalize())
}

// DeleteRepository disconnects a repository and everything indexed from it.
func (s *Service) DeleteRepository(ctx context.Context, id int64) error {
	s.invalidate(id)
	return s.store.DeleteRepository(ctx, id)
}

// Index runs the indexer.
//
// Incremental by default, from whatever commit the repository was last indexed
// at; full when asked, which is the repair path for an index somebody has
// reason to distrust.
func (s *Service) Index(ctx context.Context, id int64, full bool) (Index, error) {
	repo, err := s.store.Repository(ctx, id)
	if err != nil {
		return Index{}, err
	}
	if err := s.store.SetIndexingStatus(ctx, id, StatusIndexing, ""); err != nil {
		return Index{}, err
	}

	previous := repo.IndexedCommit
	if full {
		previous = ""
	}
	indexer := NewIndexer(s.git(repo))
	indexer.Rules = s.rules
	index, err := indexer.Index(ctx, repo, previous)
	if err != nil {
		// The status carries the reason, because a repository stuck at
		// "failed" with no message is a support ticket rather than a fix.
		_ = s.store.SetIndexingStatus(ctx, id, StatusFailed, err.Error())
		return Index{}, err
	}
	index.RepositoryID = id
	if err := s.store.ApplyIndex(ctx, index); err != nil {
		_ = s.store.SetIndexingStatus(ctx, id, StatusFailed, err.Error())
		return Index{}, err
	}
	s.invalidate(id)
	return index, nil
}

// Lookup returns the parsed index for a repository, from cache when the
// repository has not been re-indexed since it was built.
func (s *Service) Lookup(ctx context.Context, repo Repository) (*Lookup, error) {
	s.mu.RLock()
	cached, ok := s.cached[repo.ID]
	s.mu.RUnlock()
	if ok && cached.commit == repo.IndexedCommit {
		return cached.lookup, nil
	}

	index, err := s.store.LoadIndex(ctx, repo.ID)
	if err != nil {
		return nil, err
	}
	lookup := NewLookup(index)
	s.mu.Lock()
	s.cached[repo.ID] = &cachedLookup{commit: repo.IndexedCommit, lookup: lookup}
	s.mu.Unlock()
	return lookup, nil
}

func (s *Service) invalidate(id int64) {
	s.mu.Lock()
	delete(s.cached, id)
	s.mu.Unlock()
}

// LocateRequest asks where a runtime signal came from in source.
type LocateRequest struct {
	Service string `json:"service"`
	// RepositoryID pins the repository. When zero, the service name resolves
	// it.
	RepositoryID int64 `json:"repository_id,omitempty"`

	CodeFile     string `json:"code_file,omitempty"`
	CodeLine     int    `json:"code_line,omitempty"`
	CodeFunction string `json:"code_function,omitempty"`
	Stack        string `json:"stack,omitempty"`
	HTTPMethod   string `json:"http_method,omitempty"`
	HTTPRoute    string `json:"http_route,omitempty"`
	Operation    string `json:"operation,omitempty"`
	Commit       string `json:"commit,omitempty"`
}

// LocateResult is the ranked mapping plus what is already known about the best
// location.
type LocateResult struct {
	Repository Repository `json:"repository"`
	Locations  []Location `json:"locations"`
	// Findings are the static rule results at the top location, so the caller
	// does not have to make a second request to learn that the line it was
	// just pointed at has no timeout on it.
	Findings []Finding  `json:"findings,omitempty"`
	Path     []PathStep `json:"code_path,omitempty"`
}

// Locate maps a runtime signal to source.
func (s *Service) Locate(ctx context.Context, request LocateRequest) (LocateResult, error) {
	repo, err := s.resolveRepository(ctx, request.RepositoryID, request.Service)
	if err != nil {
		return LocateResult{}, err
	}
	lookup, err := s.Lookup(ctx, repo)
	if err != nil {
		return LocateResult{}, err
	}
	if request.Commit == "" {
		request.Commit = repo.IndexedCommit
	}

	locations := Locate(lookup, repo, Signal{
		Service: request.Service, CodeFile: request.CodeFile, CodeLine: request.CodeLine,
		CodeFunction: request.CodeFunction, Stack: request.Stack,
		HTTPMethod: request.HTTPMethod, HTTPRoute: request.HTTPRoute,
		Operation: request.Operation, Commit: request.Commit,
	})
	result := LocateResult{Repository: repo, Locations: locations}
	if len(locations) > 0 {
		result.Findings = lookup.FindingsAt(locations[0].File, locations[0].Line)
	}
	if route, ok := lookup.Route(request.HTTPMethod, request.HTTPRoute); ok && request.HTTPRoute != "" {
		hotspots, err := s.store.ListHotspots(ctx, repo.ID, 200)
		if err != nil {
			return result, err
		}
		result.Path = CodePath(lookup, route, hotspots)
	}
	return result, nil
}

func (s *Service) resolveRepository(ctx context.Context, id int64, service string) (Repository, error) {
	if id > 0 {
		return s.store.Repository(ctx, id)
	}
	if service == "" {
		return Repository{}, fmt.Errorf("%w: no service given", ErrNotConfigured)
	}
	repo, err := s.store.RepositoryForService(ctx, service)
	if err != nil {
		return Repository{}, fmt.Errorf("%w: %s", ErrNotConfigured, service)
	}
	return repo, nil
}

// Symbols returns the symbols in a file, or the whole repository when file is
// empty.
func (s *Service) Symbols(ctx context.Context, id int64, file string) ([]Symbol, error) {
	repo, err := s.store.Repository(ctx, id)
	if err != nil {
		return nil, err
	}
	lookup, err := s.Lookup(ctx, repo)
	if err != nil {
		return nil, err
	}
	if file == "" {
		return lookup.Symbols(), nil
	}
	return lookup.byFile[file], nil
}

// Routes returns the endpoint map.
func (s *Service) Routes(ctx context.Context, id int64) ([]Route, error) {
	repo, err := s.store.Repository(ctx, id)
	if err != nil {
		return nil, err
	}
	lookup, err := s.Lookup(ctx, repo)
	if err != nil {
		return nil, err
	}
	return lookup.Routes(), nil
}

// Findings reads static findings.
func (s *Service) Findings(ctx context.Context, filter FindingFilter) ([]Finding, error) {
	return s.store.ListFindings(ctx, filter)
}

// Hotspots reads the most recent scored window.
func (s *Service) Hotspots(ctx context.Context, id int64, limit int) ([]Hotspot, error) {
	return s.store.ListHotspots(ctx, id, limit)
}

// ScoreHotspots scores measured locations, enriches them with when the line
// last changed, and stores the window.
//
// The Git enrichment is per file rather than per line: one `git log` for a
// file is one process, and a blame per hotspot would be a hundred.
func (s *Service) ScoreHotspots(ctx context.Context, id int64, service string, from, to time.Time, stats []LocationStats) ([]Hotspot, error) {
	repo, err := s.store.Repository(ctx, id)
	if err != nil {
		return nil, err
	}
	git := s.git(repo)
	lastChange := map[string]time.Time{}
	for i, stat := range stats {
		if !stat.LastChange.IsZero() {
			continue
		}
		when, ok := lastChange[stat.File]
		if !ok {
			commits, err := git.Log(ctx, LogOptions{Ref: repo.IndexedCommit, Path: stat.File, Limit: 1})
			if err == nil && len(commits) > 0 {
				when = commits[0].When
			}
			lastChange[stat.File] = when
		}
		stats[i].LastChange = when
	}

	hotspots := Hotspots(stats, HotspotOptions{Now: to})
	if err := s.store.SaveHotspots(ctx, id, service, from, to, hotspots); err != nil {
		return hotspots, err
	}
	return hotspots, nil
}

// Blame returns the provenance of a line range.
func (s *Service) Blame(ctx context.Context, id int64, file string, start, end int) ([]BlameLine, error) {
	repo, err := s.store.Repository(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.git(repo).Blame(ctx, repo.IndexedCommit, file, start, end)
}

// Commits returns the history behind a file, or the repository when file is
// empty.
func (s *Service) Commits(ctx context.Context, id int64, file string, limit int) ([]Commit, error) {
	repo, err := s.store.Repository(ctx, id)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	return s.git(repo).Log(ctx, LogOptions{Ref: repo.DefaultBranch, Path: file, Limit: limit, WithFiles: true})
}

// Diff returns the hunks between two refs.
func (s *Service) Diff(ctx context.Context, id int64, from, to, file string) ([]Hunk, error) {
	repo, err := s.store.Repository(ctx, id)
	if err != nil {
		return nil, err
	}
	var paths []string
	if file != "" {
		paths = []string{file}
	}
	return s.git(repo).Diff(ctx, from, to, paths...)
}

// CorrelateDeployment grades a deployment against an incident, fetching the
// diff behind the deployment's commit when one is available.
func (s *Service) CorrelateDeployment(ctx context.Context, id int64, input RegressionInput) (Regression, error) {
	repo, err := s.store.Repository(ctx, id)
	if err != nil {
		return Regression{}, err
	}
	if len(input.Hunks) == 0 && input.Commit != "" {
		git := s.git(repo)
		if hunks, err := git.Diff(ctx, input.Commit+"~1", input.Commit); err == nil {
			input.Hunks = hunks
		} else if commit, err := git.Show(ctx, input.Commit); err == nil {
			// A first commit, a shallow clone or a squashed merge has no
			// parent to diff against. File-level correlation is weaker, and
			// the grading knows that.
			input.Changed = commit.Files
		}
	}
	if len(input.Hotspots) == 0 {
		hotspots, err := s.store.ListHotspots(ctx, id, 200)
		if err != nil {
			return Regression{}, err
		}
		input.Hotspots = hotspots
	}
	return CorrelateDeployment(input), nil
}

// TimeoutBudgetMS is the timeout a service's own source configures for calls
// of a kind, in milliseconds.
//
// This is the port the investigation engine reads: the DEPENDENCY_TIMEOUT
// playbook's strongest condition compares a dependency's p99 against the
// caller's budget, and until this existed nothing in the pipeline knew what
// that budget was.
//
// A service with no repository connected — the normal case for most of an
// estate — answers false with no error. An unknown budget leaves the rule's
// denominator, which is what rule 3 of the RCA design requires; it never
// becomes a default that would accuse a batch job of exceeding a timeout
// nobody set.
func (s *Service) TimeoutBudgetMS(ctx context.Context, service, connectionType string) (float64, bool, error) {
	repo, err := s.store.RepositoryForService(ctx, service)
	if err != nil {
		if errors.Is(err, ErrNotConfigured) {
			return 0, false, nil
		}
		return 0, false, err
	}
	lookup, err := s.Lookup(ctx, repo)
	if err != nil {
		return 0, false, err
	}
	ms, ok := lookup.MaxBudgetMS(callKindOf(connectionType))
	return ms, ok, nil
}

// WithQueue attaches the indexing queue. Without one, SubmitIndex refuses
// rather than running a parse of a monorepo on the caller's goroutine.
func (s *Service) WithQueue(queue Queue) *Service {
	s.queue = queue
	return s
}

// SubmitIndex hands a repository to the indexing queue.
//
// The repository is checked and marked before the queue is touched, so the
// caller learns immediately that the identifier is wrong, and the console
// polling the repository sees "indexing" from the moment the request returns
// rather than whenever a worker happens to pick the job up.
func (s *Service) SubmitIndex(ctx context.Context, id int64, full bool) error {
	if s.queue == nil {
		return ErrNoQueue
	}
	if _, err := s.store.Repository(ctx, id); err != nil {
		return err
	}
	if err := s.store.SetIndexingStatus(ctx, id, StatusIndexing, ""); err != nil {
		return err
	}
	return s.queue.Submit(IndexJob{RepositoryID: id, Full: full})
}
