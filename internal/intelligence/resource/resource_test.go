package resource_test

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/intelligence/resource"
	"github.com/helios-io/helios/internal/model"
)

const (
	mib = float64(1 << 20)
	gib = float64(1 << 30)
)

var start = time.Date(2026, 11, 7, 8, 0, 0, 0, time.UTC)

// floors is n five-minute buckets from f(i): long enough to judge at n >= 8.
func floors(n int, f func(i int) float64) []model.HeapFloor {
	out := make([]model.HeapFloor, n)
	for i := range out {
		out[i] = model.HeapFloor{Timestamp: start.Add(time.Duration(i) * 5 * time.Minute), Bytes: f(i)}
	}
	return out
}

func flat(bytes float64) []model.HeapFloor {
	return floors(24, func(int) float64 { return bytes })
}

func climbing(from, perBucket float64) []model.HeapFloor {
	return floors(24, func(i int) float64 { return from + float64(i)*perBucket })
}

// jvm is one process with a heap limit and floors.
func jvm(limit, gc float64, heap []model.HeapFloor) model.ServiceFootprint {
	return model.ServiceFootprint{
		Service: "orders", Language: "java",
		Processes: []model.ProcessFootprint{{
			Instance:  "orders-1",
			Resources: model.InstanceResources{HeapLimitBytes: limit, GCShare: gc},
			Heap:      &model.HeapSeries{Instance: "orders-1", Metric: "jvm.memory.used", LimitBytes: limit, Floors: heap},
		}},
	}
}

func container(peak, limit float64) model.ContainerFootprint {
	return model.ContainerFootprint{ID: "c1", Name: "orders-1", MemoryPeakBytes: peak, MemoryLimitBytes: limit, Floors: flat(peak / 2)}
}

func codes(findings []model.ResourceFinding) []string {
	out := []string{}
	for _, f := range findings {
		out = append(out, f.Code)
	}
	return out
}

func find(t *testing.T, findings []model.ResourceFinding, code string) model.ResourceFinding {
	t.Helper()
	for _, f := range findings {
		if f.Code == code {
			return f
		}
	}
	t.Fatalf("no %s among %v", code, codes(findings))
	return model.ResourceFinding{}
}

func TestDiagnose_AHeapMuchBiggerThanItsFloorIsOversizedAndNamesTheTarget(t *testing.T) {
	got := resource.Diagnose(jvm(4*gib, 0.01, flat(300*mib)))
	f := find(t, got.Findings, resource.HeapOversized)
	if f.Severity != model.FindingInfo {
		t.Errorf("severity = %s, nothing is failing yet", f.Severity)
	}
	// 300 MiB x 3 = 900, up to a multiple of 64 = 960 MiB; 4096 - 960 back.
	if want := 3136 * mib; f.SavingBytes != want {
		t.Errorf("saving = %.0f MiB, want 3136", f.SavingBytes/mib)
	}
	if !strings.Contains(f.Fix, "-Xmx960m") {
		t.Errorf("fix = %q, a Java heap is sized with -Xmx", f.Fix)
	}
}

func TestDiagnose_TheFixSpeaksTheRuntimesOwnSetting(t *testing.T) {
	for language, flag := range map[string]string{
		"java": "-Xmx960m", "nodejs": "--max-old-space-size=960", "go": "GOMEMLIMIT=960MiB", "dotnet": "DOTNET_GCHeapHardLimit",
	} {
		service := jvm(4*gib, 0.01, flat(300*mib))
		service.Language = language
		f := find(t, resource.Diagnose(service).Findings, resource.HeapOversized)
		if !strings.Contains(f.Fix, flag) {
			t.Errorf("%s: fix = %q, want %s", language, f.Fix, flag)
		}
	}
}

func TestDiagnose_OversizedLooksAtTheHighestFloorNotTheLowest(t *testing.T) {
	// One bucket at 1.5 GiB, most at 100 MiB. Cutting to 3x the low floor
	// would have killed the process at that peak; 1.5 GiB of 4 is not oversized.
	heap := floors(24, func(i int) float64 {
		if i == 12 {
			return 1.5 * gib
		}
		return 100 * mib
	})
	got := resource.Diagnose(jvm(4*gib, 0.01, heap))
	if slices.Contains(codes(got.Findings), resource.HeapOversized) {
		t.Errorf("findings = %v", codes(got.Findings))
	}
}

func TestDiagnose_ASmallSavingIsNotWorthAFinding(t *testing.T) {
	// 40 MiB of 300 is oversized by ratio, but the smallest sensible heap is
	// 128 MiB, and 172 MiB back is not worth anybody's restart.
	got := resource.Diagnose(jvm(300*mib, 0.01, flat(40*mib)))
	if slices.Contains(codes(got.Findings), resource.HeapOversized) {
		t.Errorf("findings = %v", codes(got.Findings))
	}
}

func TestDiagnose_TooShortAWindowJudgesNoSize(t *testing.T) {
	got := resource.Diagnose(jvm(4*gib, 0.01, floors(4, func(int) float64 { return 300 * mib })))
	if slices.Contains(codes(got.Findings), resource.HeapOversized) {
		t.Errorf("four buckets are twenty minutes, not a traffic cycle: %v", codes(got.Findings))
	}
}

func TestDiagnose_AFloorThatClimbsIsALeakAndCriticalWhenItReachesTheLimit(t *testing.T) {
	// 1 GiB + 40 MiB a bucket: 480 MiB an hour, and 2 GiB of a 3 GiB limit left.
	got := resource.Diagnose(jvm(3*gib, 0.01, climbing(1*gib, 40*mib)))
	f := find(t, got.Findings, resource.MemoryLeak)
	if f.Severity != model.FindingCritical {
		t.Errorf("severity = %s, it reaches the limit within a week", f.Severity)
	}
	if slices.Contains(codes(got.Findings), resource.HeapOversized) {
		t.Errorf("a leak is not an oversized heap: %v", codes(got.Findings))
	}
}

// The finding says where the floor stands against the limit, as measured. A
// date the line "would" reach it is a forecast, and Helios shows evidence.
func TestDiagnose_ALeakSaysTheShareOfItsLimitNotWhenItRunsOut(t *testing.T) {
	got := resource.Diagnose(jvm(3*gib, 0.01, climbing(1*gib, 40*mib)))
	f := find(t, got.Findings, resource.MemoryLeak)
	if f.SummaryPhrase == nil || f.SummaryPhrase.Key != "say.resource.memory_leak.limit" {
		t.Fatalf("phrase = %+v, want the limit share", f.SummaryPhrase)
	}
	if _, ok := f.SummaryPhrase.Args["at"]; ok {
		t.Errorf("phrase still carries a forecast time: %+v", f.SummaryPhrase.Args)
	}
	share, _ := f.SummaryPhrase.Args["share_ratio"].(float64)
	if share <= 0 || share >= 1 {
		t.Errorf("share_ratio = %v, want the last floor over 3 GiB", f.SummaryPhrase.Args["share_ratio"])
	}
	if strings.Contains(f.Summary, "at this rate") || !strings.Contains(f.Summary, "of its") {
		t.Errorf("summary = %q", f.Summary)
	}
}

func TestDiagnose_ALeakWithNoLimitToReachIsAWarning(t *testing.T) {
	got := resource.Diagnose(jvm(0, 0.01, climbing(1*gib, 40*mib)))
	if f := find(t, got.Findings, resource.MemoryLeak); f.Severity != model.FindingWarning {
		t.Errorf("severity = %s", f.Severity)
	}
}

func TestDiagnose_AFloorNearTheLimitIsTight(t *testing.T) {
	for _, tc := range []struct {
		name string
		used float64
		gc   float64
		want string
	}{
		{"three quarters, collecting calmly", 3.2 * gib, 0.01, model.FindingWarning},
		{"three quarters, collecting hard", 3.2 * gib, 0.2, model.FindingCritical},
		{"nine tenths", 3.7 * gib, 0.01, model.FindingCritical},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := resource.Diagnose(jvm(4*gib, tc.gc, flat(tc.used)))
			if f := find(t, got.Findings, resource.HeapTight); f.Severity != tc.want {
				t.Errorf("severity = %s, want %s", f.Severity, tc.want)
			}
			if slices.Contains(codes(got.Findings), resource.GCPressure) {
				t.Errorf("a full heap explains its own collections: %v", codes(got.Findings))
			}
		})
	}
}

func TestDiagnose_HeavyCollectionWithRoomToSpareIsAllocationPressure(t *testing.T) {
	got := resource.Diagnose(jvm(4*gib, 0.15, flat(1*gib)))
	if f := find(t, got.Findings, resource.GCPressure); f.Severity != model.FindingWarning {
		t.Errorf("severity = %s", f.Severity)
	}
}

func TestDiagnose_MemoryOutsideTheHeapIsNamed(t *testing.T) {
	service := jvm(1*gib, 0.01, flat(600*mib))
	service.Containers = []model.ContainerFootprint{container(2*gib, 4*gib)}
	service.Processes[0].Resources.HeapUsedBytes = 800 * mib
	service.Processes[0].Resources.NonHeapBytes = 200 * mib
	service.Processes[0].Resources.Threads = 900
	f := find(t, resource.Diagnose(service).Findings, resource.NativeGap)
	if !strings.Contains(f.Summary, "900 threads") {
		t.Errorf("summary = %q, threads are the first suspect outside the heap", f.Summary)
	}
}

func TestDiagnose_AGapIsNotJudgedAcrossReplicas(t *testing.T) {
	// Two containers and one reporting process: their memory cannot be paired.
	service := jvm(1*gib, 0.01, flat(600*mib))
	service.Containers = []model.ContainerFootprint{container(2*gib, 4*gib), container(2*gib, 4*gib)}
	service.Processes[0].Resources.HeapUsedBytes = 800 * mib
	got := resource.Diagnose(service)
	if slices.Contains(codes(got.Findings), resource.NativeGap) {
		t.Errorf("findings = %v", codes(got.Findings))
	}
}

func TestDiagnose_AContainerAtItsLimit(t *testing.T) {
	for _, tc := range []struct {
		peak float64
		want string
	}{{3.5 * gib, model.FindingWarning}, {3.9 * gib, model.FindingCritical}} {
		service := model.ServiceFootprint{Service: "worker", Language: "python",
			Containers: []model.ContainerFootprint{container(tc.peak, 4*gib)}}
		if f := find(t, resource.Diagnose(service).Findings, resource.ContainerNearLimit); f.Severity != tc.want {
			t.Errorf("peak %.1f GiB: severity = %s, want %s", tc.peak/gib, f.Severity, tc.want)
		}
	}
}

func TestDiagnose_AContainerFarBelowItsLimitHasRoomToGiveBack(t *testing.T) {
	service := model.ServiceFootprint{Service: "worker", Language: "ruby",
		Containers: []model.ContainerFootprint{container(400*mib, 4*gib)}}
	f := find(t, resource.Diagnose(service).Findings, resource.ContainerOversized)
	// 400 x 2 = 800, a multiple of 64 up = 832 MiB; 4096 - 832 back.
	if want := 3264 * mib; f.SavingBytes != want {
		t.Errorf("saving = %.0f MiB, want 3264", f.SavingBytes/mib)
	}
}

func TestDiagnose_NoLimitIsSaidAndNoLimitIsNotOversized(t *testing.T) {
	c := container(400*mib, 0)
	c.Unlimited = true
	got := resource.Diagnose(model.ServiceFootprint{Service: "worker", Language: "php", Containers: []model.ContainerFootprint{c}})
	find(t, got.Findings, resource.NoMemoryLimit)
	if slices.Contains(codes(got.Findings), resource.ContainerOversized) {
		t.Errorf("findings = %v", codes(got.Findings))
	}
}

func TestDiagnose_AClusterTaskIsNamedByItsServiceNotItsIDs(t *testing.T) {
	for name, want := range map[string]string{
		// global: <service>.<node id>.<task id>
		"portainer_agent.dwgqz06ibgwjx208rhljnqxdr.jr7wdck9kq0inc9jsesy6v7dk": "portainer_agent",
		// replicated: <service>.<slot>.<task id>
		"runbook_web.2.jr7wdck9kq0inc9jsesy6v7dk": "runbook_web.2",
		// not a task: as it is
		"bugshop-postgres-1": "bugshop-postgres-1",
	} {
		c := container(400*mib, 0)
		c.Unlimited = true
		c.Name = name
		got := resource.Diagnose(model.ServiceFootprint{Service: "worker", Containers: []model.ContainerFootprint{c}})
		f := find(t, got.Findings, resource.NoMemoryLimit)
		if f.Subject != want || !strings.HasPrefix(f.Summary, want+" has no memory limit") {
			t.Errorf("%s: subject %q, summary %q; want %q", name, f.Subject, f.Summary, want)
		}
	}
}

func TestDiagnose_ContainerMemoryThatNeverComesDownIsClimbingForAnyLanguage(t *testing.T) {
	c := container(2*gib, 4*gib)
	c.Floors = climbing(1*gib, 40*mib)
	got := resource.Diagnose(model.ServiceFootprint{Service: "worker", Language: "rust", Containers: []model.ContainerFootprint{c}})
	if f := find(t, got.Findings, resource.MemoryClimbing); f.Severity != model.FindingWarning {
		t.Errorf("severity = %s: without a heap metric this is a suspicion, not a verdict", f.Severity)
	}
}

func TestDiagnose_ARuntimeHeapOutranksTheContainersClimb(t *testing.T) {
	// The heap is flat, so the climb is not a heap leak: the container's floor
	// would blame the wrong thing when a better witness exists.
	service := jvm(4*gib, 0.01, flat(2*gib))
	c := container(3*gib, 4*gib)
	c.Floors = climbing(1*gib, 40*mib)
	service.Containers = []model.ContainerFootprint{c}
	if got := resource.Diagnose(service); slices.Contains(codes(got.Findings), resource.MemoryClimbing) {
		t.Errorf("findings = %v", codes(got.Findings))
	}
}

func TestDiagnose_CPU(t *testing.T) {
	saturated := model.ContainerFootprint{ID: "c", MemoryPeakBytes: 1 * gib, MemoryLimitBytes: 2 * gib, CPUMeanCores: 0.9, CPUPeakCores: 1, CPULimitCores: 1}
	got := resource.Diagnose(model.ServiceFootprint{Service: "s", Language: "go", Containers: []model.ContainerFootprint{saturated}})
	if f := find(t, got.Findings, resource.CPUSaturated); f.Severity != model.FindingCritical {
		t.Errorf("severity = %s", f.Severity)
	}

	// A spike is not a state: the peak alone says nothing about the normal load.
	spike := saturated
	spike.CPUMeanCores = 0.2
	got = resource.Diagnose(model.ServiceFootprint{Service: "s", Language: "go", Containers: []model.ContainerFootprint{spike}})
	if slices.Contains(codes(got.Findings), resource.CPUSaturated) {
		t.Errorf("findings = %v", codes(got.Findings))
	}

	throttled := spike
	throttled.CPUThrottled = 0.3
	got = resource.Diagnose(model.ServiceFootprint{Service: "s", Language: "go", Containers: []model.ContainerFootprint{throttled}})
	find(t, got.Findings, resource.CPUThrottled)

	process := model.ServiceFootprint{Service: "s", Language: "go", Processes: []model.ProcessFootprint{{
		Instance: "s-1", Resources: model.InstanceResources{CPUMean: 0.9, CPUPeak: 1},
	}}}
	find(t, resource.Diagnose(process).Findings, resource.CPUSaturated)
}

func TestDiagnose_SaysWhatItCannotSee(t *testing.T) {
	python := model.ServiceFootprint{Service: "orders", Language: "python", Containers: []model.ContainerFootprint{container(1*gib, 2*gib)}}
	got := resource.Diagnose(python)
	if got.Depth != model.DepthContainer {
		t.Errorf("depth = %s", got.Depth)
	}
	f := find(t, got.Findings, resource.RuntimeBlind)
	if !strings.Contains(f.Fix, "opentelemetry-instrumentation-system-metrics") {
		t.Errorf("fix = %q", f.Fix)
	}

	// A database sends no telemetry of its own, and instrumenting it is not
	// the answer: telling every Postgres to add an SDK is noise.
	postgres := python
	postgres.Language = ""
	if got := resource.Diagnose(postgres); slices.Contains(codes(got.Findings), resource.RuntimeBlind) {
		t.Errorf("findings = %v", codes(got.Findings))
	}

	if got := resource.Diagnose(jvm(4*gib, 0.01, flat(2*gib))); got.Depth != model.DepthRuntime {
		t.Errorf("depth = %s with a heap reported", got.Depth)
	}
}

func TestDiagnose_AddsUpReplicas(t *testing.T) {
	a, b := container(1*gib, 2*gib), container(3*gib, 4*gib)
	a.CPUMeanCores, b.CPUMeanCores = 0.5, 0.25
	got := resource.Diagnose(model.ServiceFootprint{Service: "s", Containers: []model.ContainerFootprint{a, b}})
	if got.Replicas != 2 || got.MemoryBytes != 4*gib || got.MemoryLimitBytes != 6*gib || math.Abs(got.CPUCores-0.75) > 1e-9 {
		t.Errorf("got %+v", got)
	}

	// One replica without a limit means the service as a whole has none.
	b.MemoryLimitBytes = 0
	got = resource.Diagnose(model.ServiceFootprint{Service: "s", Containers: []model.ContainerFootprint{a, b}})
	if got.MemoryLimitBytes != 0 {
		t.Errorf("limit = %.0f", got.MemoryLimitBytes)
	}
}

func TestDiagnose_WithoutAContainerProcessMemoryIsTheTotal(t *testing.T) {
	got := resource.Diagnose(model.ServiceFootprint{Service: "s", Language: "go", Processes: []model.ProcessFootprint{
		{Instance: "a", Resources: model.InstanceResources{MemoryBytes: 1 * gib}},
		{Instance: "b", Resources: model.InstanceResources{MemoryBytes: 2 * gib}},
	}})
	if got.MemoryBytes != 3*gib || got.Replicas != 2 {
		t.Errorf("got %+v", got)
	}
}

func TestDiagnose_MostUrgentFindingFirst(t *testing.T) {
	c := container(3.9*gib, 4*gib)
	c.CPUThrottled = 0.3
	got := resource.Diagnose(model.ServiceFootprint{Service: "s", Language: "python", Containers: []model.ContainerFootprint{c}})
	if len(got.Findings) < 3 || got.Findings[0].Severity != model.FindingCritical ||
		got.Findings[len(got.Findings)-1].Severity != model.FindingInfo {
		t.Errorf("findings = %+v", got.Findings)
	}
}

func TestDiagnose_ReplicasWithTheSameProblemAreOneFinding(t *testing.T) {
	service := jvm(4*gib, 0.01, flat(300*mib))
	second := service.Processes[0]
	second.Instance = "orders-2"
	third := service.Processes[0]
	third.Instance = "orders-3"
	// The third is worse: it is what the finding should lead with.
	third.Heap = &model.HeapSeries{Instance: "orders-3", LimitBytes: 4 * gib, Floors: flat(3.8 * gib)}
	service.Processes = append(service.Processes, second, third)

	got := resource.Diagnose(service)
	oversized := find(t, got.Findings, resource.HeapOversized)
	if oversized.Others != 1 {
		t.Errorf("others = %d, want the second replica counted", oversized.Others)
	}
	if want := 2 * 3136 * mib; oversized.SavingBytes != want {
		t.Errorf("saving = %.0f MiB, want both replicas' 6272", oversized.SavingBytes/mib)
	}
	if tight := find(t, got.Findings, resource.HeapTight); tight.Subject != "orders-3" {
		t.Errorf("subject = %s", tight.Subject)
	}
}

func TestRank_WorstThenLargest(t *testing.T) {
	services := []model.ServiceResources{
		{Service: "big-calm", MemoryBytes: 8 * gib, Findings: []model.ResourceFinding{{Severity: model.FindingInfo}}},
		{Service: "small-critical", MemoryBytes: 1 * gib, Findings: []model.ResourceFinding{{Severity: model.FindingCritical}}},
		{Service: "small-calm", MemoryBytes: 1 * gib},
		{Service: "bigger-warning", MemoryBytes: 2 * gib, Findings: []model.ResourceFinding{{Severity: model.FindingWarning}}},
		{Service: "warning", MemoryBytes: 1 * gib, Findings: []model.ResourceFinding{{Severity: model.FindingWarning}}},
	}
	resource.Rank(services)
	var got []string
	for _, s := range services {
		got = append(got, s.Service)
	}
	want := []string{"small-critical", "bigger-warning", "warning", "big-calm", "small-calm"}
	if !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestDiagnose_ARuntimeWithNoHeapLimitStillShowsMemoryOutsideIt(t *testing.T) {
	// A Node container at 253 of 256 MiB whose heap is 30 MiB.
	got := resource.Diagnose(model.ServiceFootprint{
		Service: "gateway", Language: "nodejs",
		Containers: []model.ContainerFootprint{{ID: "c1", Name: "gateway-1", MemoryPeakBytes: 253 * mib, MemoryLimitBytes: 256 * mib, Floors: flat(240 * mib)}},
		Processes: []model.ProcessFootprint{{
			Instance:  "6add720f",
			Resources: model.InstanceResources{HeapUsedBytes: 30 * mib},
			Heap:      &model.HeapSeries{Instance: "6add720f", Metric: "v8js.memory.heap.used", Floors: flat(27 * mib)},
		}},
	})
	find(t, got.Findings, resource.ContainerNearLimit)
	find(t, got.Findings, resource.NativeGap)
}

func TestDiagnose_OneProcessInOneContainerIsCalledByTheContainersName(t *testing.T) {
	// An SDK's instance id is a UUID nobody can find on a host.
	service := jvm(4*gib, 0.01, flat(300*mib))
	service.Containers = []model.ContainerFootprint{{ID: "c1", Name: "orders-1", MemoryPeakBytes: 1 * gib, MemoryLimitBytes: 2 * gib}}
	service.Processes[0].Instance = "6add720f-4f33"
	if f := find(t, resource.Diagnose(service).Findings, resource.HeapOversized); f.Subject != "orders-1" || !strings.Contains(f.Summary, "orders-1") {
		t.Errorf("subject = %q, summary = %q", f.Subject, f.Summary)
	}
}

func TestDiagnose_ARuntimeThatCountsNoThreadsIsNotSaidToHaveNone(t *testing.T) {
	got := resource.Diagnose(model.ServiceFootprint{
		Service: "gateway", Language: "nodejs",
		Containers: []model.ContainerFootprint{{ID: "c1", MemoryPeakBytes: 253 * mib, MemoryLimitBytes: 512 * mib}},
		Processes:  []model.ProcessFootprint{{Instance: "p", Resources: model.InstanceResources{HeapUsedBytes: 30 * mib}}},
	})
	if f := find(t, got.Findings, resource.NativeGap); strings.Contains(f.Summary, "0 threads") {
		t.Errorf("summary = %q: no thread metric is not zero threads", f.Summary)
	}
}
