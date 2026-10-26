package alerting

import (
	"path"
	"slices"
)

// Policy routes alerts to channels by what they are rather than by which rule
// raised them: "every critical alert in production pages the on-call", written
// once instead of on every rule. A rule's own channels still receive it; a
// policy adds to them, never replaces them.
//
// Every list is a filter and an empty one matches anything, so a policy with
// nothing but channels receives every alert.
type Policy struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Enabled    bool       `json:"enabled"`
	Severities []Severity `json:"severities"`
	// Services are glob patterns ("checkout", "pay*"), so a policy can follow
	// a family of services without being edited for each new one.
	Services     []string `json:"services"`
	Environments []string `json:"environments"`
	Kinds        []Kind   `json:"kinds"`
	ChannelIDs   []int64  `json:"channel_ids"`
}

// Matches reports whether this policy routes the alert.
func (p Policy) Matches(alert Alert) bool {
	if !p.Enabled {
		return false
	}
	if len(p.Severities) > 0 && !slices.Contains(p.Severities, alert.Rule.Severity) {
		return false
	}
	if len(p.Kinds) > 0 && !slices.Contains(p.Kinds, alert.Rule.Kind) {
		return false
	}
	if len(p.Environments) > 0 && !slices.Contains(p.Environments, alert.State.Environment) {
		return false
	}
	if len(p.Services) > 0 && !slices.ContainsFunc(p.Services, func(pattern string) bool {
		matched, err := path.Match(pattern, alert.State.Service)
		return err == nil && matched
	}) {
		return false
	}
	return true
}
