package opamp

import (
	"bytes"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The effective configuration an agent reports is what it runs, and what it
// runs includes the credentials it exports with: an Authorization header, a
// database password or DSN for a receiver, the SIRIUS key itself once the
// agent has expanded it from the environment. Those values are replaced
// before the text is stored, because the console shows it to everyone who may
// read settings.
//
// The configuration is read as YAML and walked, not matched line by line: a
// block scalar ("private_key: |") continues on lines that carry no key, and a
// secret under a secret-named mapping ("credentials:") is nested. Whatever is
// under a secret-named key is replaced whole, except a value that is only a
// reference to where the secret comes from (${env:SIRIUS_API_KEY}): that says
// how the agent is configured and holds nothing. Every other string is still
// scrubbed of what looks like a credential wherever it sits: bearer tokens,
// SIRIUS keys, a URL's password, key=value secrets.
//
// A file that is not YAML is not stored at all: there is no telling where its
// secrets are.

const redacted = "[REDACTED]"

var (
	secretKey  = regexp.MustCompile(`(?i)(password|passwd|pwd|secret|token|api[_-]?key|apikey|authorization|credential|private[_-]?key|bearer|pem|dsn|datasource|connection[_-]?string|conn[_-]?str)`)
	reference  = regexp.MustCompile(`^\$\{[^}]+\}$`)
	bearer     = regexp.MustCompile(`(?i)(bearer\s+)[^\s"']+`)
	siriusKey  = regexp.MustCompile(`(?:srsk|hlsk)_[A-Za-z0-9]{8}_[A-Za-z0-9_\-]{20,}`)
	urlUser    = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.\-]*://[^/@\s:]+):[^/@\s]+@`)
	pairSecret = regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|api[_-]?key|apikey)=([^&\s;,'"]+)`)
)

// Redact returns the configuration with its secrets replaced, and false when
// it is not YAML and so cannot be redacted.
func Redact(config string) (string, bool) {
	if strings.TrimSpace(config) == "" {
		return "", true
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(config), &doc); err != nil {
		return "", false
	}
	// A collector configuration is a mapping. Text of another shape still
	// parses (a TOML line "password = hunter2" is one plain YAML string), but
	// it has no keys to tell a secret by.
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return "", false
	}
	walk(&doc, false)
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return "", false
	}
	_ = enc.Close()
	return out.String(), true
}

// walk replaces secrets in place. Under a secret-named key every scalar is
// replaced, however deep.
func walk(n *yaml.Node, secret bool) {
	switch n.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, child := range n.Content {
			walk(child, secret)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			walk(value, secret || secretKey.MatchString(key.Value))
		}
	case yaml.ScalarNode:
		value := strings.TrimSpace(n.Value)
		switch {
		case secret && value != "" && !reference.MatchString(value):
			n.Value, n.Style, n.Tag = redacted, 0, "!!str"
		default:
			n.Value = scrub(n.Value)
		}
	}
}

// scrub replaces what looks like a credential inside an ordinary string.
func scrub(s string) string {
	s = bearer.ReplaceAllStringFunc(s, func(match string) string {
		scheme := bearer.FindStringSubmatch(match)[1]
		if reference.MatchString(match[len(scheme):]) {
			return match
		}
		return scheme + redacted
	})
	s = siriusKey.ReplaceAllString(s, redacted)
	s = urlUser.ReplaceAllString(s, "${1}:"+redacted+"@")
	s = pairSecret.ReplaceAllString(s, "${1}="+redacted)
	return s
}
