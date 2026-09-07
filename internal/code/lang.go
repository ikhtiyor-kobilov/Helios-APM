package code

import (
	"path"
	"regexp"
	"strings"
)

// Language detection and the per-language table the generic scanner is driven
// by.
//
// Go gets a real parser (parse_go.go) because the platform is written in Go,
// its own repository is the first one anybody will index, and `go/ast` is free
// precision. Every other language gets the scanner in parse_scan.go, driven by
// the table below. That is a deliberate ceiling: the scanner finds
// declarations, calls and block context, and does not pretend to resolve types.
// The rules that consume it are written to be evidence-carrying for exactly
// that reason — a finding shows the line it fired on, so a wrong one is
// obvious rather than authoritative.

// Language is a source language the indexer understands.
type Language string

const (
	LangGo         Language = "go"
	LangTypeScript Language = "typescript"
	LangJavaScript Language = "javascript"
	LangJava       Language = "java"
	LangPython     Language = "python"
	LangUnknown    Language = ""
)

// DetectLanguage grades a path by extension.
//
// By extension only: content sniffing costs a read per file during a walk that
// is already IO-bound, and every language here is unambiguous by suffix.
func DetectLanguage(file string) Language {
	switch strings.ToLower(path.Ext(file)) {
	case ".go":
		return LangGo
	case ".ts", ".tsx":
		return LangTypeScript
	case ".js", ".jsx", ".mjs", ".cjs":
		return LangJavaScript
	case ".java":
		return LangJava
	case ".py":
		return LangPython
	default:
		return LangUnknown
	}
}

// Indexable reports whether a path is worth parsing.
//
// Vendored trees, build output and test fixtures are excluded: they inflate
// the symbol index, they are never the answer to "where did this incident
// come from", and node_modules alone can be more files than the repository.
func Indexable(file string) bool {
	if DetectLanguage(file) == LangUnknown {
		return false
	}
	for _, segment := range strings.Split(file, "/") {
		switch segment {
		case "node_modules", "vendor", "dist", "build", "target", "out",
			".git", "__pycache__", ".venv", "venv", "testdata", "generated":
			return false
		}
	}
	return !strings.HasSuffix(file, ".min.js") && !strings.HasSuffix(file, ".pb.go")
}

// langSpec drives the generic scanner for one language.
type langSpec struct {
	lang Language
	// braces is false for languages whose blocks are indentation-delimited.
	braces bool

	lineComment  []string
	blockComment [2]string

	// functions capture a declaration. Each pattern must expose a `name`
	// group and may expose `recv` (a receiver or class qualifier).
	functions []*regexp.Regexp
	classes   []*regexp.Regexp
	imports   []*regexp.Regexp

	// routes capture `method` and `path`; annotations capture a path and take
	// their method from the annotation name.
	routes      []*regexp.Regexp
	annotations []*regexp.Regexp

	loops    []*regexp.Regexp
	tryBlock *regexp.Regexp
	catch    *regexp.Regexp
	async    []string
}

var (
	// The call matcher is shared: an identifier, possibly dotted, followed by
	// an open parenthesis. `skipCallees` removes the keywords that look like
	// calls in every C-family language.
	callPattern = regexp.MustCompile(`([A-Za-z_$][A-Za-z0-9_$]*(?:\.[A-Za-z_$][A-Za-z0-9_$]*)*)\s*\(`)
	skipCallees = map[string]struct{}{
		"if": {}, "for": {}, "while": {}, "switch": {}, "catch": {}, "return": {},
		"function": {}, "func": {}, "def": {}, "class": {}, "new": {}, "print": {},
		"super": {}, "this": {}, "typeof": {}, "await": {}, "yield": {}, "with": {},
		"elif": {}, "except": {}, "assert": {}, "raise": {}, "throw": {}, "and": {},
		"or": {}, "not": {}, "in": {}, "range": {}, "len": {},
	}
	// `retries = 3`, `retries: 3`, `retries := 3`, `withRetries(3)`. The
	// assignment forms are what four languages between them actually write.
	attemptsPattern = regexp.MustCompile(`(?i)(?:retries|retry|max_attempts|maxattempts|max_retries|attempts|maxretries)\s*[=:(]{1,2}\s*(\d+)`)
)

var langSpecs = map[Language]*langSpec{
	LangTypeScript: tsSpec(LangTypeScript),
	LangJavaScript: tsSpec(LangJavaScript),
	LangJava:       javaSpec(),
	LangPython:     pythonSpec(),
}

func tsSpec(lang Language) *langSpec {
	return &langSpec{
		lang:         lang,
		braces:       true,
		lineComment:  []string{"//"},
		blockComment: [2]string{"/*", "*/"},
		functions: []*regexp.Regexp{
			// `export async function create(...)`
			regexp.MustCompile(`^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s+(?P<name>[A-Za-z_$][\w$]*)\s*\(`),
			// `const create = async (...) =>`
			regexp.MustCompile(`^\s*(?:export\s+)?(?:const|let|var)\s+(?P<name>[A-Za-z_$][\w$]*)\s*=\s*(?:async\s*)?\(`),
			// A class member: `async create(dto: Dto) {`. Kept last so the
			// forms above win, and anchored on the brace so a call is not
			// mistaken for a declaration.
			regexp.MustCompile(`^\s{2,}(?:public\s+|private\s+|protected\s+|static\s+)*(?:async\s+)?(?P<name>[A-Za-z_$][\w$]*)\s*\([^;]*\)\s*(?::\s*[^{;]+)?\{\s*$`),
		},
		classes: []*regexp.Regexp{
			regexp.MustCompile(`^\s*(?:export\s+)?(?:abstract\s+)?class\s+(?P<name>[A-Za-z_$][\w$]*)`),
			regexp.MustCompile(`^\s*(?:export\s+)?interface\s+(?P<name>[A-Za-z_$][\w$]*)`),
		},
		imports: []*regexp.Regexp{
			regexp.MustCompile(`^\s*import\s+.*from\s+['"](?P<path>[^'"]+)['"]`),
			regexp.MustCompile(`require\(['"](?P<path>[^'"]+)['"]\)`),
		},
		routes: []*regexp.Regexp{
			// Express/Koa/Fastify: `app.get('/orders', handler)`
			regexp.MustCompile(`(?:app|router|server|api)\.(?P<method>get|post|put|patch|delete|head|options|all)\(\s*['"` + "`" + `](?P<path>[^'"` + "`" + `]+)`),
		},
		annotations: []*regexp.Regexp{
			// NestJS: `@Get(':id')`
			regexp.MustCompile(`^\s*@(?P<method>Get|Post|Put|Patch|Delete|Head|Options|All)\(\s*['"` + "`" + `]?(?P<path>[^'"` + "`" + `)]*)`),
			regexp.MustCompile(`^\s*@Controller\(\s*['"` + "`" + `]?(?P<path>[^'"` + "`" + `)]*)`),
		},
		loops: []*regexp.Regexp{
			regexp.MustCompile(`^\s*(?:for|while)\s*\(`),
			regexp.MustCompile(`\.(?:forEach|map|flatMap)\(`),
			regexp.MustCompile(`^\s*do\s*\{`),
		},
		tryBlock: regexp.MustCompile(`^\s*try\s*\{`),
		catch:    regexp.MustCompile(`catch\s*\(\s*(?P<caught>[\w$.]*)`),
		async:    []string{"async ", "await "},
	}
}

func javaSpec() *langSpec {
	return &langSpec{
		lang:         LangJava,
		braces:       true,
		lineComment:  []string{"//"},
		blockComment: [2]string{"/*", "*/"},
		functions: []*regexp.Regexp{
			// A method declaration: modifiers, a return type, a name, an
			// argument list and an opening brace on the same line. Requiring
			// the brace is what keeps a call from matching.
			regexp.MustCompile(`^\s*(?:@\w+\s+)*(?:public|private|protected|static|final|synchronized|abstract|default|native|\s)*[\w<>\[\],.?\s]+\s+(?P<name>[A-Za-z_][\w$]*)\s*\([^;]*\)\s*(?:throws\s[\w,.\s]+)?\{\s*$`),
		},
		classes: []*regexp.Regexp{
			regexp.MustCompile(`^\s*(?:public\s+|abstract\s+|final\s+)*class\s+(?P<name>[A-Za-z_][\w$]*)`),
			regexp.MustCompile(`^\s*(?:public\s+)?interface\s+(?P<name>[A-Za-z_][\w$]*)`),
		},
		imports: []*regexp.Regexp{
			regexp.MustCompile(`^\s*import\s+(?:static\s+)?(?P<path>[\w.*]+)\s*;`),
		},
		annotations: []*regexp.Regexp{
			regexp.MustCompile(`^\s*@(?P<method>Get|Post|Put|Patch|Delete)Mapping\(\s*(?:value\s*=\s*)?['"](?P<path>[^'"]*)`),
			regexp.MustCompile(`^\s*@RequestMapping\(\s*(?:value\s*=\s*)?['"](?P<path>[^'"]*)`),
		},
		loops: []*regexp.Regexp{
			regexp.MustCompile(`^\s*(?:for|while)\s*\(`),
			regexp.MustCompile(`\.(?:forEach|stream\(\)\.map)\(`),
			regexp.MustCompile(`^\s*do\s*\{`),
		},
		tryBlock: regexp.MustCompile(`^\s*try\s*[({]`),
		catch:    regexp.MustCompile(`catch\s*\(\s*(?:final\s+)?(?P<caught>[\w$.|\s]+?)\s+\w+\s*\)`),
	}
}

func pythonSpec() *langSpec {
	return &langSpec{
		lang:        LangPython,
		braces:      false,
		lineComment: []string{"#"},
		functions: []*regexp.Regexp{
			regexp.MustCompile(`^\s*(?:async\s+)?def\s+(?P<name>[A-Za-z_]\w*)\s*\(`),
		},
		classes: []*regexp.Regexp{
			regexp.MustCompile(`^\s*class\s+(?P<name>[A-Za-z_]\w*)`),
		},
		imports: []*regexp.Regexp{
			regexp.MustCompile(`^\s*from\s+(?P<path>[\w.]+)\s+import\s`),
			regexp.MustCompile(`^\s*import\s+(?P<path>[\w.]+)`),
		},
		annotations: []*regexp.Regexp{
			// Flask: `@app.route("/orders", methods=["POST"])`; FastAPI:
			// `@app.post("/orders")`.
			regexp.MustCompile(`^\s*@\w+\.(?P<method>get|post|put|patch|delete|route)\(\s*['"](?P<path>[^'"]*)`),
		},
		loops: []*regexp.Regexp{
			regexp.MustCompile(`^\s*(?:for|while)\s`),
		},
		tryBlock: regexp.MustCompile(`^\s*try\s*:`),
		catch:    regexp.MustCompile(`^\s*except\s*(?P<caught>[\w.() ]*)\s*:?`),
		async:    []string{"async def", "await "},
	}
}

// namedGroup pulls a named capture out of a match, or "" when the pattern has
// no such group.
func namedGroup(re *regexp.Regexp, match []string, name string) string {
	for i, group := range re.SubexpNames() {
		if group == name && i < len(match) {
			return strings.TrimSpace(match[i])
		}
	}
	return ""
}
