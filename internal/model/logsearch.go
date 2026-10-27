package model

import (
	"errors"
	"fmt"
	"strings"
)

// LogSearch is a log query typed into one box:
//
//	service:checkout level:error @http.status:500 "connection refused" -healthcheck
//
// Words and quoted phrases must all be in the body (case-insensitive); a
// leading minus excludes one. `service:`, `env:`, `level:`, `trace:` and
// `span:` are the stream's own filters, and `@key:value` is an exact match on
// a log attribute (`-@key:value` its exclusion). Every part narrows: there is
// no OR, because a line that matches either of two searches is two searches.
//
// A word with a colon that names no field — `error:timeout`, `user:42` — is
// text, not a mistake: log lines are full of them, and refusing the search
// would punish the reader for typing what they saw.
type LogSearch struct {
	Service     string
	Environment string
	MinSeverity Severity
	TraceID     TraceID
	SpanID      SpanID

	Terms    []string
	Excludes []string

	Attributes        map[string]string
	ExcludeAttributes map[string]string
}

// maxSearchParts bounds a query. Each part is a predicate over the body, and
// a pasted paragraph would be a query of a hundred substring scans.
const maxSearchParts = 24

// ParseLogSearch reads a query typed into the log search box.
func ParseLogSearch(input string) (LogSearch, error) {
	parts, err := splitSearch(input)
	if err != nil {
		return LogSearch{}, err
	}
	if len(parts) > maxSearchParts {
		return LogSearch{}, fmt.Errorf("a search has at most %d parts, this one has %d", maxSearchParts, len(parts))
	}

	var s LogSearch
	for _, part := range parts {
		if err := s.add(part); err != nil {
			return LogSearch{}, err
		}
	}
	return s, nil
}

type searchPart struct {
	text    string
	negated bool
	// quoted text is always body text, whatever colons it contains.
	quoted bool
}

func (s *LogSearch) add(part searchPart) error {
	if part.quoted {
		s.addText(part.text, part.negated)
		return nil
	}

	if rest, ok := strings.CutPrefix(part.text, "@"); ok {
		key, value, found := strings.Cut(rest, ":")
		if !found || key == "" || value == "" {
			return fmt.Errorf("%q: an attribute is written @key:value", part.text)
		}
		value = unquote(value)
		if part.negated {
			setPair(&s.ExcludeAttributes, key, value)
		} else {
			setPair(&s.Attributes, key, value)
		}
		return nil
	}

	field, value, found := strings.Cut(part.text, ":")
	if !found || value == "" || !isSearchField(field) {
		s.addText(part.text, part.negated)
		return nil
	}
	if part.negated {
		return fmt.Errorf("-%s: only text and @attributes can be excluded", field)
	}
	value = unquote(value)

	switch strings.ToLower(field) {
	case "service":
		return setOnce(&s.Service, value, "service")
	case "env":
		return setOnce(&s.Environment, value, "env")
	case "level":
		severity, ok := SeverityFromLevel(value)
		if !ok {
			return fmt.Errorf("level:%s is not one of trace, debug, info, warn, error, fatal", value)
		}
		if s.MinSeverity != SeverityUnspecified && s.MinSeverity != severity {
			return errors.New("level is given twice")
		}
		s.MinSeverity = severity
	case "trace":
		id, err := ParseTraceID(value)
		if err != nil {
			return fmt.Errorf("trace:%s: %w", value, err)
		}
		s.TraceID = id
	case "span":
		id, err := ParseSpanID(value)
		if err != nil {
			return fmt.Errorf("span:%s: %w", value, err)
		}
		s.SpanID = id
	}
	return nil
}

func (s *LogSearch) addText(text string, negated bool) {
	if negated {
		s.Excludes = append(s.Excludes, text)
	} else {
		s.Terms = append(s.Terms, text)
	}
}

func isSearchField(name string) bool {
	switch strings.ToLower(name) {
	case "service", "env", "level", "trace", "span":
		return true
	}
	return false
}

func setOnce(dst *string, value, name string) error {
	if *dst != "" && *dst != value {
		return fmt.Errorf("%s is given twice", name)
	}
	*dst = value
	return nil
}

func setPair(dst *map[string]string, key, value string) {
	if *dst == nil {
		*dst = map[string]string{}
	}
	(*dst)[key] = value
}

func unquote(value string) string {
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		return value[1 : len(value)-1]
	}
	return value
}

// splitSearch cuts the input at whitespace outside double quotes. A quote
// may open a whole part ("connection refused") or a value inside one
// (@user.name:"Ann Lee"); either must be closed.
func splitSearch(input string) ([]searchPart, error) {
	var (
		parts   []searchPart
		current strings.Builder
		inQuote bool
		started bool
		part    searchPart
	)
	flush := func() {
		if !started {
			return
		}
		text := current.String()
		if part.quoted {
			text = unquote(text)
		}
		if text != "" {
			part.text = text
			parts = append(parts, part)
		}
		current.Reset()
		started, part = false, searchPart{}
	}

	for _, r := range input {
		switch {
		case r == '"':
			if !started {
				started, part.quoted = true, true
			} else if current.Len() == 0 && part.negated {
				part.quoted = true
			}
			inQuote = !inQuote
			current.WriteRune(r)
		case !inQuote && (r == ' ' || r == '\t' || r == '\n'):
			flush()
		case !started && r == '-':
			started, part.negated = true, true
		default:
			started = true
			current.WriteRune(r)
		}
	}
	if inQuote {
		return nil, errors.New("a quote is opened and never closed")
	}
	flush()
	return parts, nil
}
