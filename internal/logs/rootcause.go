package logs

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

/*
 * Finding where a log line's failure started.
 *
 * A log line is a symptom reported by whichever process happened to notice.
 * The cause is usually somewhere else: further down the call that carried it,
 * in the frame of a stack trace that belongs to the application rather than to
 * a library, or in a deploy that went out minutes before the first line of its
 * shape. This file holds the arithmetic for the first two — pure functions
 * over a trace and a block of text — so the handler that joins them to the
 * stores stays a sequence of reads.
 */

// Frame is one line of a stack trace, in whichever language printed it.
type Frame struct {
	Function string `json:"function,omitempty"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	// App is false for frames inside a runtime, a framework or a dependency.
	// The first App frame is where the application's own code was when it
	// failed, which is the line somebody opens first.
	App bool `json:"app"`
}

var (
	// Go: "main.(*Server).handle(...)" then "\t/src/app/server.go:42 +0x1d".
	goFile = regexp.MustCompile(`^\s+(\S+\.go):(\d+)(?:\s+\+0x[0-9a-f]+)?\s*$`)
	// Java and Kotlin: "at com.acme.Orders.place(Orders.java:88)".
	javaFrame = regexp.MustCompile(`^\s*at\s+([\w$.<>/]+)\(([^:()]+)(?::(\d+))?\)`)
	// Python: `File "/app/orders.py", line 12, in place`.
	pyFrame = regexp.MustCompile(`^\s*File "([^"]+)", line (\d+)(?:, in (\S+))?`)
	// .NET: "at Acme.Orders.Place() in /src/Orders.cs:line 42".
	dotnetFrame = regexp.MustCompile(`^\s*at\s+(.+?)\s+in\s+(.+?):line (\d+)`)
	// Node: "at place (/app/src/orders.js:12:5)" or "at /app/src/orders.js:12:5".
	nodeNamed = regexp.MustCompile(`^\s*at\s+(?:async\s+)?(.+?)\s+\((.+?):(\d+):\d+\)\s*$`)
	nodeBare  = regexp.MustCompile(`^\s*at\s+(?:async\s+)?((?:/|[A-Za-z]:\\|file://|node:)\S+?):(\d+):\d+\s*$`)
	// Ruby: "/app/orders.rb:12:in `place'".
	rubyFrame = regexp.MustCompile("^\\s*(/\\S+\\.rb):(\\d+):in [`'](.+?)'")
)

// ParseFrames reads every stack frame it recognises out of a block of text.
//
// It is deliberately forgiving: a stack trace inside a log body has been
// through a logger, a JSON encoder and sometimes a line-length limit, and
// half of one is still worth reading. Lines it does not recognise are skipped.
func ParseFrames(text string) []Frame {
	if text == "" {
		return nil
	}
	// A trace that came through a JSON field keeps its newlines escaped.
	if !strings.Contains(text, "\n") && strings.Contains(text, `\n`) {
		text = strings.ReplaceAll(strings.ReplaceAll(text, `\n`, "\n"), `\t`, "\t")
	}

	lines := strings.Split(text, "\n")
	frames := make([]Frame, 0, 8)
	for i := 0; i < len(lines) && len(frames) < 64; i++ {
		line := strings.TrimRight(lines[i], "\r")

		if m := goFile.FindStringSubmatch(line); m != nil {
			frame := Frame{File: m[1], Line: atoi(m[2])}
			if i > 0 {
				frame.Function = goFunction(lines[i-1])
			}
			frames = append(frames, classify(frame))
			continue
		}
		if m := dotnetFrame.FindStringSubmatch(line); m != nil {
			frames = append(frames, classify(Frame{Function: strings.TrimSpace(m[1]), File: m[2], Line: atoi(m[3])}))
			continue
		}
		if m := pyFrame.FindStringSubmatch(line); m != nil {
			frames = append(frames, classify(Frame{File: m[1], Line: atoi(m[2]), Function: m[3]}))
			continue
		}
		if m := nodeNamed.FindStringSubmatch(line); m != nil && looksLikePath(m[2]) {
			frames = append(frames, classify(Frame{Function: m[1], File: m[2], Line: atoi(m[3])}))
			continue
		}
		if m := nodeBare.FindStringSubmatch(line); m != nil {
			frames = append(frames, classify(Frame{File: m[1], Line: atoi(m[2])}))
			continue
		}
		if m := javaFrame.FindStringSubmatch(line); m != nil {
			frames = append(frames, classify(Frame{Function: m[1], File: m[2], Line: atoi(m[3])}))
			continue
		}
		if m := rubyFrame.FindStringSubmatch(line); m != nil {
			frames = append(frames, classify(Frame{File: m[1], Line: atoi(m[2]), Function: m[3]}))
		}
	}

	// Python prints the innermost frame last; everything else prints it
	// first. Frames are returned innermost first so the culprit is always
	// the first App frame, whichever language wrote them.
	if len(frames) > 1 && strings.Contains(text, "Traceback (most recent call last)") {
		for i, j := 0, len(frames)-1; i < j; i, j = i+1, j-1 {
			frames[i], frames[j] = frames[j], frames[i]
		}
	}
	return frames
}

// Culprit is the innermost frame in the application's own code, or the
// innermost frame of all when every frame is a library's.
func Culprit(frames []Frame) (Frame, bool) {
	for _, frame := range frames {
		if frame.App {
			return frame, true
		}
	}
	if len(frames) > 0 {
		return frames[0], true
	}
	return Frame{}, false
}

func goFunction(line string) string {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "goroutine ") {
		return ""
	}
	if i := strings.LastIndex(line, "("); i > 0 {
		line = line[:i]
	}
	return line
}

func looksLikePath(s string) bool {
	return strings.ContainsAny(s, "/\\") || strings.HasPrefix(s, "node:")
}

// libraryMarkers are path and package fragments that put a frame outside the
// application. A false positive only moves the culprit one frame up the
// stack, which is why this is a list and not a judgement.
var libraryMarkers = []string{
	"node_modules", "node:internal", "node:", "internal/process", "site-packages", "dist-packages",
	"/usr/lib/", "/usr/local/lib/", "/go/pkg/mod/", "/pkg/mod/", "/usr/local/go/src/", "go/src/runtime/",
	"<frozen", "/gems/", "/ruby/", "/.nuget/",
}

var libraryPackages = []string{
	"java.", "javax.", "jdk.", "sun.", "kotlin.", "kotlinx.", "scala.", "org.springframework.",
	"org.apache.", "io.netty.", "reactor.", "com.fasterxml.", "System.", "Microsoft.", "runtime.",
	"net/http.", "database/sql.", "github.com/", "golang.org/", "google.golang.org/", "go.opentelemetry.io/",
}

func classify(frame Frame) Frame {
	frame.App = true
	path := strings.ReplaceAll(frame.File, "\\", "/")
	for _, marker := range libraryMarkers {
		if strings.Contains(path, marker) {
			frame.App = false
			return frame
		}
	}
	for _, prefix := range libraryPackages {
		if strings.HasPrefix(frame.Function, prefix) {
			frame.App = false
			return frame
		}
	}
	return frame
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// Origin is where an error in a trace began, and the path to it from the root.
type Origin struct {
	Span model.TraceSpan
	// Chain is the failed calls from the outermost to Span, inclusive. A
	// chain of one means the error was raised where it was reported.
	Chain []model.TraceSpan
	// Depth is Span's distance from the root of the trace.
	Depth int
}

// FindOrigin picks the span an error in a trace started in.
//
// Errors propagate upwards: a database refuses, the repository raises, the
// handler returns 500, the gateway logs it. Every one of those spans is marked
// failed, and only the deepest one is the cause. So the answer is the failed
// span with no failed child, and among several — a fan-out where two calls
// failed — the earliest, because the later ones are usually the retries and
// the fallbacks reacting to it.
//
// near, when set, breaks a tie in favour of the subtree the log line was
// written in: the reader asked about that line, not about the trace's other
// failure.
func FindOrigin(spans []model.TraceSpan, near model.SpanID) (Origin, bool) {
	if len(spans) == 0 {
		return Origin{}, false
	}
	byID := make(map[model.SpanID]int, len(spans))
	for i, span := range spans {
		byID[span.SpanID] = i
	}
	failedChild := make(map[model.SpanID]bool, len(spans))
	for _, span := range spans {
		if isFailed(span) {
			failedChild[span.ParentSpanID] = true
		}
	}

	depth := func(i int) int {
		d := 0
		for seen := 0; seen < len(spans); seen++ {
			parent, ok := byID[spans[i].ParentSpanID]
			if !ok || parent == i {
				break
			}
			i = parent
			d++
		}
		return d
	}
	under := func(i int, ancestor model.SpanID) bool {
		for seen := 0; seen <= len(spans); seen++ {
			if spans[i].SpanID == ancestor {
				return true
			}
			parent, ok := byID[spans[i].ParentSpanID]
			if !ok || parent == i {
				return false
			}
			i = parent
		}
		return false
	}

	candidates := make([]int, 0, 4)
	for i, span := range spans {
		if isFailed(span) && !failedChild[span.SpanID] {
			candidates = append(candidates, i)
		}
	}
	if len(candidates) == 0 {
		return Origin{}, false
	}

	var zero model.SpanID
	sort.SliceStable(candidates, func(a, b int) bool {
		ia, ib := candidates[a], candidates[b]
		if near != zero {
			na, nb := under(ia, near), under(ib, near)
			if na != nb {
				return na
			}
		}
		if !spans[ia].Start.Equal(spans[ib].Start) {
			return spans[ia].Start.Before(spans[ib].Start)
		}
		return depth(ia) > depth(ib)
	})

	pick := candidates[0]
	chain := []model.TraceSpan{spans[pick]}
	for i, seen := pick, 0; seen < len(spans); seen++ {
		parent, ok := byID[spans[i].ParentSpanID]
		if !ok || parent == i {
			break
		}
		i = parent
		if isFailed(spans[i]) {
			chain = append(chain, spans[i])
		}
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return Origin{Span: spans[pick], Chain: chain, Depth: depth(pick)}, true
}

// isFailed is the request grading's definition (clickhouse requests.go): an
// error status, or a 5xx no error rule cleared.
func isFailed(span model.TraceSpan) bool {
	if span.Status == model.StatusError.String() {
		return true
	}
	_, cleared := span.Attributes[model.ErrorRuleAttribute]
	return span.HTTPStatusCode >= 500 && !cleared
}

// FirstBad finds the first bucket of a volume series that carries the
// pattern, and whether the pattern was absent for the leading part of the
// window — the difference between "this started at 14:02" and "this has
// always been here".
func FirstBad(points []model.LogVolumePoint) (first time.Time, isNew bool, total uint64) {
	leadingEmpty := 0
	found := false
	for _, point := range points {
		total += point.Total
		if point.Total == 0 {
			if !found {
				leadingEmpty++
			}
			continue
		}
		if !found {
			first, found = point.Timestamp, true
		}
	}
	// New means quiet for at least a quarter of the lookback before it
	// appeared. A pattern that shows up in the second bucket of a day is a
	// pattern that was always there and the window happened to start on it.
	isNew = found && len(points) > 0 && leadingEmpty*4 >= len(points)
	return first, isNew, total
}
