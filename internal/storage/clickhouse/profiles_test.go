package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestBuildFlamegraphQuery_GroupsStacksAndRanksThem(t *testing.T) {
	sql, args := buildFlamegraphQuery("`helios`", model.ProfileFilter{
		Range:       testRange(),
		Service:     "checkout",
		ProfileType: "cpu",
		SampleType:  "cpu",
	})

	if !strings.Contains(sql, "GROUP BY stack") {
		t.Errorf("stacks are not merged:\n%s", sql)
	}
	if !strings.Contains(sql, "ORDER BY value DESC") {
		t.Errorf("rows are not ranked by weight:\n%s", sql)
	}
	for _, want := range []string{"service_name = ?", "profile_type = ?", "sample_type = ?"} {
		if !strings.Contains(sql, want) {
			t.Errorf("missing %q in:\n%s", want, sql)
		}
	}
	// The limit is the last argument, as everywhere else in this package.
	if got := args[len(args)-1]; got != defaultStackLimit {
		t.Errorf("limit = %v, want the default %d", got, defaultStackLimit)
	}
}

// An empty sample type means "whichever this profile has", not "every
// measurement summed together": alloc_objects and alloc_space in one number is
// not a quantity that exists.
func TestBuildFlamegraphQuery_OmitsAnEmptySampleType(t *testing.T) {
	sql, _ := buildFlamegraphQuery("`helios`", model.ProfileFilter{
		Range: testRange(), Service: "checkout", ProfileType: "cpu",
	})
	if strings.Contains(sql, "sample_type = ?") {
		t.Errorf("an empty sample type filtered anyway:\n%s", sql)
	}
}

func TestBuildFlamegraphQuery_AppliesTheCallersScope(t *testing.T) {
	sql, args := buildFlamegraphQuery("`helios`", model.ProfileFilter{
		Range:           testRange(),
		ProfileType:     "cpu",
		AllowedServices: []string{"checkout"},
	})
	if !strings.Contains(sql, "service_name IN") {
		t.Errorf("scope not applied:\n%s", sql)
	}
	if !containsArg(args, "checkout") {
		t.Errorf("args %v do not carry the scoped service", args)
	}
}

func TestBoundedStackLimit(t *testing.T) {
	cases := []struct{ in, want int }{
		{0, defaultStackLimit},
		{-3, defaultStackLimit},
		{250, 250},
		{maxStackLimit + 1, maxStackLimit},
	}
	for _, tc := range cases {
		if got := boundedStackLimit(tc.in); got != tc.want {
			t.Errorf("boundedStackLimit(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

// The total is asked for separately because the flamegraph query is truncated
// by design: a percentage computed against the rows that survived the limit
// would inflate every frame in the picture.
func TestBuildFlamegraphTotalQuery_IsUnlimitedAndUngrouped(t *testing.T) {
	sql, _ := buildFlamegraphTotalQuery("`helios`", model.ProfileFilter{
		Range: testRange(), Service: "checkout", ProfileType: "cpu", SampleType: "cpu", Limit: 10,
	})
	if strings.Contains(sql, "GROUP BY") || strings.Contains(sql, "LIMIT") {
		t.Errorf("the total query is narrowed by the row limit:\n%s", sql)
	}
	if !strings.Contains(sql, "sum(value)") {
		t.Errorf("the total is not a sum:\n%s", sql)
	}
}

func TestBuildProfileTypesQuery_ReportsWhatWasActuallyReceived(t *testing.T) {
	sql, args := buildProfileTypesQuery("`helios`", model.ProfileFilter{
		Range:           testRange(),
		AllowedServices: []string{"checkout", "cart"},
	})

	for _, want := range []string{
		"GROUP BY service_name, deployment_env, profile_type, sample_type, sample_unit",
		"max(timestamp)",
		"count()",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("missing %q in:\n%s", want, sql)
		}
	}
	if !containsArg(args, "cart") {
		t.Errorf("args %v do not carry the scope", args)
	}
}

// An unscoped caller (nil) sees everything; a caller scoped to nothing sees
// nothing. The distinction is the same one ServiceFilter documents, and
// getting it backwards here would leak every service's profiles.
func TestBuildProfileTypesQuery_EmptyScopeMatchesNothing(t *testing.T) {
	sql, _ := buildProfileTypesQuery("`helios`", model.ProfileFilter{
		Range: testRange(), AllowedServices: []string{},
	})
	if !strings.Contains(sql, "1 = 0") {
		t.Errorf("an empty scope did not exclude everything:\n%s", sql)
	}

	sql, _ = buildProfileTypesQuery("`helios`", model.ProfileFilter{Range: testRange()})
	if strings.Contains(sql, "1 = 0") {
		t.Errorf("an unscoped caller was excluded:\n%s", sql)
	}
}
