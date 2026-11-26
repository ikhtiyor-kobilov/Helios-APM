// Package resource says what each service holds of its machine and why.
//
// Every language has a container or a process, so how much and against what
// limit can be said of all of them. Why takes a witness from inside: a runtime
// that reports its heap. The rules read the two together, and each one states
// the numbers it used, like the rest of the intelligence plane, so the console
// can show the arithmetic rather than ask for trust. Where nothing inside
// reports, that is a finding of its own and not a guess.
//
// What this package cannot say is which object or which function holds the
// memory: that takes a profile, and every fix that needs one says so.
package resource

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"

	"github.com/helios-io/helios/internal/intelligence/leak"
	"github.com/helios-io/helios/internal/model"
)

// The finding codes.
const (
	MemoryLeak         = "memory_leak"
	HeapTight          = "heap_tight"
	HeapOversized      = "heap_oversized"
	GCPressure         = "gc_pressure"
	NativeGap          = "native_gap"
	ContainerNearLimit = "container_near_limit"
	ContainerOversized = "container_oversized"
	NoMemoryLimit      = "no_memory_limit"
	MemoryClimbing     = "memory_climbing"
	CPUSaturated       = "cpu_saturated"
	CPUThrottled       = "cpu_throttled"
	RuntimeBlind       = "runtime_blind"
)

const (
	mib = float64(1 << 20)

	// A floor at three quarters of the limit leaves a collector little room to
	// work in; at nine tenths the next burst is an out-of-memory error.
	heapTightShare    = 0.75
	heapCriticalShare = 0.90
	// A tenth of wall time in collection is the line the console already draws.
	gcHeavy = 0.10
	// 85% is the investigation's saturation line, and 95% of a memory limit is
	// one allocation burst from the kernel's OOM killer.
	saturated           = 0.85
	memoryCriticalShare = 0.95
	// The CPU quota's line, the same the infrastructure page draws in red.
	throttledShare = 0.25

	// Below a quarter of its limit a service has room to give back.
	oversizedShare = 0.25
	// A generational collector wants about three times what survives it to run
	// without working for itself. A container has no collector to feed, and
	// twice its peak is a limit it can burst under.
	heapHeadroom      = 3
	containerHeadroom = 2
	roundTo           = 64 * mib
	minimumTarget     = 128 * mib
	// Less than this back is not worth a restart.
	minimumSaving = 256 * mib

	// Memory outside the heap worth naming: half as much again as the heap and
	// the runtime's own pools, and at least this much.
	nativeGapShare = 0.5
	nativeGapBytes = 128 * mib
)

// Diagnose judges one service.
func Diagnose(f model.ServiceFootprint) model.ServiceResources {
	out := model.ServiceResources{
		Service: f.Service, Language: f.Language, Depth: model.DepthContainer,
		Containers: f.Containers, Processes: f.Processes,
		Replicas: max(len(f.Containers), len(f.Processes)),
	}
	totals(&out, f)

	var found []model.ResourceFinding
	heapWitness := false
	for _, p := range f.Processes {
		if p.Heap != nil && len(p.Heap.Floors) > 0 {
			heapWitness = true
			out.Depth = model.DepthRuntime
		}
		p.Instance = readableName(f, p.Instance)
		found = append(found, processFindings(f.Language, p)...)
	}
	for _, c := range f.Containers {
		found = append(found, containerFindings(f.Language, c, heapWitness)...)
	}
	if len(f.Containers) == 1 && len(f.Processes) == 1 {
		process := f.Processes[0]
		process.Instance = readableName(f, process.Instance)
		found = append(found, nativeGap(f.Language, f.Containers[0], process)...)
	}
	if !heapWitness && f.Language != "" {
		found = append(found, blind(f))
	}
	out.Findings = collapse(found)
	return out
}

// readableName is what to call a process in a sentence. An SDK's instance id is
// often a UUID nobody can find on a host; with one process in one container, the
// container's name is the same thing in words.
func readableName(f model.ServiceFootprint, instance string) string {
	if len(f.Containers) == 1 && len(f.Processes) == 1 && f.Containers[0].Name != "" {
		return f.Containers[0].Name
	}
	return instance
}

// Rank puts the service to look at first on top: the most urgent finding, then
// the most memory.
func Rank(services []model.ServiceResources) {
	slices.SortStableFunc(services, func(a, b model.ServiceResources) int {
		return cmp.Or(
			cmp.Compare(worst(a.Findings), worst(b.Findings)),
			cmp.Compare(b.MemoryBytes, a.MemoryBytes),
			cmp.Compare(a.Service, b.Service),
		)
	})
}

func worst(findings []model.ResourceFinding) int {
	rank := severityRank("")
	for _, f := range findings {
		rank = min(rank, severityRank(f.Severity))
	}
	return rank
}

func severityRank(severity string) int {
	switch severity {
	case model.FindingCritical:
		return 0
	case model.FindingWarning:
		return 1
	case model.FindingInfo:
		return 2
	}
	return 3
}

func totals(out *model.ServiceResources, f model.ServiceFootprint) {
	if len(f.Containers) > 0 {
		limited := true
		for _, c := range f.Containers {
			out.MemoryBytes += c.MemoryPeakBytes
			out.MemoryLimitBytes += c.MemoryLimitBytes
			out.CPUCores += c.CPUMeanCores
			limited = limited && c.MemoryLimitBytes > 0
		}
		if !limited {
			out.MemoryLimitBytes = 0
		}
		return
	}
	for _, p := range f.Processes {
		out.MemoryBytes += p.Resources.MemoryBytes
	}
}

// processFindings reads one runtime's heap. The floor is what survives a
// collection, so it is what the process needs: the peak only says how much it
// was allowed to use before collecting.
func processFindings(language string, p model.ProcessFootprint) []model.ResourceFinding {
	r := p.Resources
	var out []model.ResourceFinding
	if r.CPUMean >= saturated {
		out = append(out, cpuSaturated(language, p.Instance, r.CPUMean))
	}

	verdict := leak.Result{Verdict: leak.Insufficient}
	var recent, highest, limit float64
	if p.Heap != nil && len(p.Heap.Floors) > 0 {
		limit = p.Heap.LimitBytes
		verdict = leak.Analyze(points(p.Heap.Floors), limit)
		recent, highest = floorsOf(p.Heap.Floors)
	}

	tight := false
	switch {
	case verdict.Verdict == leak.Leak:
		out = append(out, memoryLeak(language, p.Instance, verdict))
	case limit > 0 && recent >= heapTightShare*limit:
		tight = true
		out = append(out, heapTight(language, p.Instance, recent, limit, r.GCShare))
	}
	if r.GCShare >= gcHeavy && !tight {
		out = append(out, gcPressure(language, p.Instance, r.GCShare))
	}
	if verdict.Verdict == leak.Stable && limit > 0 && highest <= oversizedShare*limit && r.GCShare < gcHeavy {
		if f, ok := heapOversized(language, p.Instance, highest, limit, r.HeapCommittedBytes); ok {
			out = append(out, f)
		}
	}
	return out
}

// swarmTask is the name Docker Swarm gives a task's container:
// <service>.<slot>.<task id> for a replicated service and
// <service>.<node id>.<task id> for a global one, both ids 25 lowercase
// letters and digits.
var swarmTask = regexp.MustCompile(`^(.+)\.([0-9]+|[a-z0-9]{25})\.[a-z0-9]{25}$`)

// readableContainer names a container the way an operator does. A finding
// that opened with "portainer_agent.dwgqz06ibgwjx208rhljnqxdr.jr7wdck9kq0i…"
// made the reader parse two ids to learn it was about portainer_agent; the
// ids say which task, which the page's replica count already covers. A
// replicated task keeps its slot (web.2), which an operator does use.
func readableContainer(name string) string {
	m := swarmTask.FindStringSubmatch(name)
	if m == nil {
		return name
	}
	if len(m[2]) < 25 {
		return m[1] + "." + m[2]
	}
	return m[1]
}

func containerFindings(language string, c model.ContainerFootprint, heapWitness bool) []model.ResourceFinding {
	var out []model.ResourceFinding
	subject := readableContainer(c.Name)
	if subject == "" {
		subject = c.ID
	}

	verdict := leak.Result{Verdict: leak.Insufficient}
	if len(c.Floors) > 0 {
		verdict = leak.Analyze(points(c.Floors), c.MemoryLimitBytes)
	}

	if c.Unlimited {
		target := targetFor(c.MemoryPeakBytes, containerHeadroom)
		out = append(out, model.ResourceFinding{
			Code: NoMemoryLimit, Severity: model.FindingInfo, Subject: subject,
			Summary:       fmt.Sprintf("%s has no memory limit of its own and peaked at %s; it may take the whole host", subject, bytesText(c.MemoryPeakBytes)),
			SummaryPhrase: model.Say("say.resource.no_memory_limit", "subject", subject, "peak_bytes", c.MemoryPeakBytes),
			Fix:           fmt.Sprintf("Set a memory limit near %s, twice this window's peak. Check a busy day's peak first.", bytesText(target)),
			FixPhrase:     model.Say("say.resource.no_memory_limit.fix", "target_bytes", target),
		})
	}
	if limit := c.MemoryLimitBytes; limit > 0 {
		share := c.MemoryPeakBytes / limit
		switch {
		case share >= saturated:
			severity := model.FindingWarning
			if share >= memoryCriticalShare {
				severity = model.FindingCritical
			}
			out = append(out, model.ResourceFinding{
				Code: ContainerNearLimit, Severity: severity, Subject: subject,
				Summary:       fmt.Sprintf("%s reached %s of its %s limit (%.0f%%); past it the kernel kills the process", subject, bytesText(c.MemoryPeakBytes), bytesText(limit), share*100),
				SummaryPhrase: model.Say("say.resource.container_near_limit", "subject", subject, "peak_bytes", c.MemoryPeakBytes, "limit_bytes", limit, "share_ratio", share),
				Fix:           "Find out whether it needs this memory before raising the limit: a runtime with a heap often fills whatever it is given.",
				FixPhrase:     model.Say("say.resource.container_near_limit.fix"),
			})
		case share <= oversizedShare && verdict.Verdict != leak.Insufficient:
			target := targetFor(c.MemoryPeakBytes, containerHeadroom)
			if saving := limit - target; saving >= minimumSaving {
				out = append(out, model.ResourceFinding{
					Code: ContainerOversized, Severity: model.FindingInfo, Subject: subject, SavingBytes: saving,
					Summary:       fmt.Sprintf("%s peaked at %s of its %s limit (%.0f%%)", subject, bytesText(c.MemoryPeakBytes), bytesText(limit), share*100),
					SummaryPhrase: model.Say("say.resource.container_oversized", "subject", subject, "peak_bytes", c.MemoryPeakBytes, "limit_bytes", limit, "share_ratio", share),
					Fix:           fmt.Sprintf("Lower the limit to about %s, twice this window's peak. Check a busy day's peak first.", bytesText(target)),
					FixPhrase:     model.Say("say.resource.container_oversized.fix", "target_bytes", target),
				})
			}
		}
	}
	if !heapWitness && verdict.Verdict == leak.Leak {
		out = append(out, model.ResourceFinding{
			Code: MemoryClimbing, Severity: model.FindingWarning, Subject: subject,
			Summary:       fmt.Sprintf("%s's lowest memory rose %s an hour and did not come back. No heap metric confirms a leak: an allocator can also keep memory it no longer uses", subject, bytesText(verdict.SlopePerHour)),
			SummaryPhrase: model.Say("say.resource.memory_climbing", "subject", subject, "slope_bytes", verdict.SlopePerHour),
			Fix:           fmt.Sprintf("Take a memory profile with %s now and again in an hour, and compare what grew.", heapTool(language)),
			FixPhrase:     model.Say("say.resource.memory_climbing.fix", "tool", heapTool(language)),
		})
	}

	if limit := c.CPULimitCores; limit > 0 && c.CPUMeanCores/limit >= saturated {
		out = append(out, cpuSaturated(language, subject, c.CPUMeanCores/limit))
	}
	if c.CPUThrottled >= throttledShare {
		out = append(out, model.ResourceFinding{
			Code: CPUThrottled, Severity: model.FindingWarning, Subject: subject,
			Summary:       fmt.Sprintf("%s spent %.0f%% of its scheduling periods stopped at its CPU quota", subject, c.CPUThrottled*100),
			SummaryPhrase: model.Say("say.resource.cpu_throttled", "subject", subject, "share_ratio", c.CPUThrottled),
			Fix:           fmt.Sprintf("Raise the CPU limit, or find what is spending it with %s. A runtime that sizes its thread pools from the host's core count, not its quota, throttles itself.", cpuTool(language)),
			FixPhrase:     model.Say("say.resource.cpu_throttled.fix", "tool", cpuTool(language)),
		})
	}
	return out
}

func cpuSaturated(language, subject string, share float64) model.ResourceFinding {
	return model.ResourceFinding{
		Code: CPUSaturated, Severity: model.FindingCritical, Subject: subject,
		Summary:       fmt.Sprintf("%s averaged %.0f%% of the CPU it may use: this is its normal state, not a spike", subject, share*100),
		SummaryPhrase: model.Say("say.resource.cpu_saturated", "subject", subject, "share_ratio", share),
		Fix:           fmt.Sprintf("Find what is spending it with %s, then fix that or add replicas.", cpuTool(language)),
		FixPhrase:     model.Say("say.resource.cpu_saturated.fix", "tool", cpuTool(language)),
	}
}

func memoryLeak(language, subject string, v leak.Result) model.ResourceFinding {
	severity := model.FindingWarning
	summary := fmt.Sprintf("%s's heap floor rose %.0f%%, %s an hour, and never came back", subject, v.Growth*100, bytesText(v.SlopePerHour))
	phrase := model.Say("say.resource.memory_leak", "subject", subject, "growth_ratio", v.Growth, "slope_bytes", v.SlopePerHour)
	// Critical when the measured slope would use up the headroom left within
	// a week (leak.Analyze). The finding states the headroom, not the date.
	if !v.ExhaustedAt.IsZero() {
		severity = model.FindingCritical
	}
	if v.Limit > 0 && v.Last > 0 {
		share := v.Last / v.Limit
		summary = fmt.Sprintf("%s; the floor is %.0f%% of its %s limit", summary, share*100, bytesText(v.Limit))
		phrase = model.Say("say.resource.memory_leak.limit", "subject", subject, "growth_ratio", v.Growth, "slope_bytes", v.SlopePerHour,
			"share_ratio", share, "limit_bytes", v.Limit)
	}
	return model.ResourceFinding{
		Code: MemoryLeak, Severity: severity, Subject: subject, Summary: summary, SummaryPhrase: phrase,
		Fix:       fmt.Sprintf("Take two heap profiles with %s an hour apart and compare what grew: that is what holds on. A restart buys time and hides the evidence.", heapTool(language)),
		FixPhrase: model.Say("say.resource.memory_leak.fix", "tool", heapTool(language)),
	}
}

func heapTight(language, subject string, floor, limit, gc float64) model.ResourceFinding {
	share := floor / limit
	severity := model.FindingWarning
	if share >= heapCriticalShare || gc >= gcHeavy {
		severity = model.FindingCritical
	}
	return model.ResourceFinding{
		Code: HeapTight, Severity: severity, Subject: subject,
		Summary:       fmt.Sprintf("%s's heap keeps %s of its %s limit (%.0f%%) even after collections; %.1f%% of its time goes to collecting", subject, bytesText(floor), bytesText(limit), share*100, gc*100),
		SummaryPhrase: model.Say("say.resource.heap_tight", "subject", subject, "floor_bytes", floor, "limit_bytes", limit, "share_ratio", share, "gc_ratio", gc),
		Fix:           fmt.Sprintf("Raise the heap limit if this much data is expected. If not, see what fills it with %s.", heapTool(language)),
		FixPhrase:     model.Say("say.resource.heap_tight.fix", "tool", heapTool(language)),
	}
}

func gcPressure(language, subject string, gc float64) model.ResourceFinding {
	return model.ResourceFinding{
		Code: GCPressure, Severity: model.FindingWarning, Subject: subject,
		Summary:       fmt.Sprintf("%s spends %.1f%% of its time collecting garbage with room left in its heap: it allocates too much, too fast", subject, gc*100),
		SummaryPhrase: model.Say("say.resource.gc_pressure", "subject", subject, "gc_ratio", gc),
		Fix:           fmt.Sprintf("See what allocates most with %s: a bigger heap only delays this.", heapTool(language)),
		FixPhrase:     model.Say("say.resource.gc_pressure.fix", "tool", heapTool(language)),
	}
}

func heapOversized(language, subject string, highest, limit, committed float64) (model.ResourceFinding, bool) {
	target := targetFor(highest, heapHeadroom)
	saving := limit - target
	if saving < minimumSaving {
		return model.ResourceFinding{}, false
	}
	summary := fmt.Sprintf("%s needs at most %s after collections and may take %s (%.0f%%). A runtime grows to its limit before it works hard to collect, so this much memory in use is not this much needed", subject, bytesText(highest), bytesText(limit), highest/limit*100)
	phrase := model.Say("say.resource.heap_oversized", "subject", subject, "floor_bytes", highest, "limit_bytes", limit, "share_ratio", highest/limit)
	if committed > 0 {
		summary = fmt.Sprintf("%s; it has taken %s from the system", summary, bytesText(committed))
		phrase = model.Say("say.resource.heap_oversized.committed", "subject", subject, "floor_bytes", highest, "limit_bytes", limit, "share_ratio", highest/limit, "committed_bytes", committed)
	}
	flag := heapFlag(language, target)
	return model.ResourceFinding{
		Code: HeapOversized, Severity: model.FindingInfo, Subject: subject, SavingBytes: saving,
		Summary: summary, SummaryPhrase: phrase,
		Fix:       fmt.Sprintf("Set %s, three times the floor. Check a busy day's floor first, then watch time in GC after the change.", flag),
		FixPhrase: model.Say("say.resource.heap_oversized.fix", "flag", flag),
	}, true
}

// nativeGap compares a container with the one process inside it. With replicas
// the two lists cannot be paired: a container's metrics carry no instance id.
func nativeGap(language string, c model.ContainerFootprint, p model.ProcessFootprint) []model.ResourceFinding {
	inside := p.Resources.HeapUsedBytes + p.Resources.NonHeapBytes
	gap := c.MemoryPeakBytes - inside
	if inside <= 0 || gap < nativeGapBytes || gap < nativeGapShare*inside {
		return nil
	}
	// A runtime that does not count its threads reports none: that is not zero.
	summary := fmt.Sprintf("%s of the container's %s is outside what the runtime reports (%s): thread stacks, direct buffers or native libraries", bytesText(gap), bytesText(c.MemoryPeakBytes), bytesText(inside))
	phrase := model.Say("say.resource.native_gap", "gap_bytes", gap, "peak_bytes", c.MemoryPeakBytes, "inside_bytes", inside)
	if threads := p.Resources.Threads; threads > 0 {
		summary = fmt.Sprintf("%s of the container's %s is outside what the runtime reports (%s), with %.0f threads: thread stacks, direct buffers or native libraries", bytesText(gap), bytesText(c.MemoryPeakBytes), bytesText(inside), threads)
		phrase = model.Say("say.resource.native_gap.threads", "gap_bytes", gap, "peak_bytes", c.MemoryPeakBytes, "inside_bytes", inside, "threads", threads)
	}
	return []model.ResourceFinding{{
		Code: NativeGap, Severity: model.FindingWarning, Subject: p.Instance,
		Summary: summary, SummaryPhrase: phrase,
		Fix:       fmt.Sprintf("Look outside the heap: %s. A heap profile will not show this memory.", nativeTool(language)),
		FixPhrase: model.Say("say.resource.native_gap.fix", "tool", nativeTool(language)),
	}}
}

func blind(f model.ServiceFootprint) model.ResourceFinding {
	subject := f.Service
	how := runtimeMetrics(f.Language)
	return model.ResourceFinding{
		Code: RuntimeBlind, Severity: model.FindingInfo, Subject: subject,
		Summary:       fmt.Sprintf("Only %s's outside is visible: how much memory, not why. Its runtime sends no heap metric", subject),
		SummaryPhrase: model.Say("say.resource.runtime_blind", "subject", subject),
		Fix:           fmt.Sprintf("Add %s to see its heap and collections.", how),
		FixPhrase:     model.Say("say.resource.runtime_blind.fix", "how", how),
	}
}

// collapse leaves one finding per code: the worst, naming its subject, with the
// others counted and their savings added. Most urgent first.
func collapse(found []model.ResourceFinding) []model.ResourceFinding {
	slices.SortStableFunc(found, func(a, b model.ResourceFinding) int {
		return cmp.Compare(severityRank(a.Severity), severityRank(b.Severity))
	})
	out := make([]model.ResourceFinding, 0, len(found))
	at := map[string]int{}
	for _, f := range found {
		i, seen := at[f.Code]
		if !seen {
			at[f.Code] = len(out)
			out = append(out, f)
			continue
		}
		out[i].Others++
		out[i].SavingBytes += f.SavingBytes
	}
	return out
}

func points(floors []model.HeapFloor) []leak.Point {
	out := make([]leak.Point, len(floors))
	for i, f := range floors {
		out[i] = leak.Point{At: f.Timestamp, Floor: f.Bytes}
	}
	return out
}

// floorsOf is the lowest floor of the window's last third, where the heap is
// now, and the highest of all, what it has needed: judging a size from the low
// one would cut a heap below what it reached an hour ago.
func floorsOf(floors []model.HeapFloor) (recent, highest float64) {
	recent = math.Inf(1)
	for i, f := range floors {
		highest = math.Max(highest, f.Bytes)
		if i >= len(floors)-max(len(floors)/3, 1) {
			recent = math.Min(recent, f.Bytes)
		}
	}
	return recent, highest
}

// targetFor is headroom times what was used, up to a round number.
func targetFor(used float64, headroom float64) float64 {
	return math.Max(math.Ceil(used*headroom/roundTo)*roundTo, minimumTarget)
}

func bytesText(b float64) string {
	if b >= 1<<30 {
		return fmt.Sprintf("%.1f GiB", b/(1<<30))
	}
	return fmt.Sprintf("%.0f MiB", b/mib)
}

// heapFlag is the setting that sizes this runtime's heap.
func heapFlag(language string, target float64) string {
	megabytes := int64(target / mib)
	switch language {
	case "java":
		return fmt.Sprintf("-Xmx%dm", megabytes)
	case "nodejs":
		return fmt.Sprintf("--max-old-space-size=%d", megabytes)
	case "go":
		return fmt.Sprintf("GOMEMLIMIT=%dMiB", megabytes)
	case "dotnet":
		return fmt.Sprintf("DOTNET_GCHeapHardLimit=0x%X", int64(target))
	}
	return fmt.Sprintf("heap limit = %d MiB", megabytes)
}

// heapTool names what takes a memory profile in this language.
func heapTool(language string) string {
	switch language {
	case "java":
		return "JFR or async-profiler"
	case "go":
		return "pprof (heap)"
	case "nodejs":
		return "V8 heap snapshot"
	case "dotnet":
		return "dotnet-gcdump"
	case "python":
		return "memray"
	case "ruby":
		return "derailed_benchmarks"
	case "php":
		return "php-meminfo"
	case "rust":
		return "jemalloc's heap profiler"
	}
	return "memory profiler"
}

// cpuTool names what takes a CPU profile in this language.
func cpuTool(language string) string {
	switch language {
	case "java":
		return "async-profiler"
	case "go":
		return "pprof (cpu)"
	case "nodejs":
		return "node --cpu-prof"
	case "dotnet":
		return "dotnet-trace"
	case "python":
		return "py-spy"
	case "ruby":
		return "rbspy"
	case "php":
		return "Excimer"
	case "rust":
		return "perf"
	}
	return "CPU profiler"
}

// nativeTool names where to look for memory outside the heap.
func nativeTool(language string) string {
	switch language {
	case "java":
		return "-XX:NativeMemoryTracking=summary and jcmd VM.native_memory"
	case "nodejs":
		return "process.memoryUsage(): external and arrayBuffers"
	case "go":
		return "cgo allocations and goroutine stacks"
	case "dotnet":
		return "dotnet-dump and native interop"
	}
	return "native memory, thread stacks"
}

// runtimeMetrics names what makes a runtime report its heap.
func runtimeMetrics(language string) string {
	switch language {
	case "java":
		return "OTEL_METRICS_EXPORTER=otlp on the Java agent"
	case "nodejs":
		return "@opentelemetry/instrumentation-runtime-node"
	case "go":
		return "go.opentelemetry.io/contrib/instrumentation/runtime"
	case "dotnet":
		return "OpenTelemetry.Instrumentation.Runtime"
	case "python":
		return "opentelemetry-instrumentation-system-metrics"
	}
	return "OpenTelemetry runtime metrics"
}
