package opamp

import (
	"regexp"
	"strings"
)

// The effective configuration an agent reports is what it runs, and what it
// runs includes the credentials it exports with: an Authorization header, a
// database password for a receiver, the HELIOS key itself when the agent
// expanded it from the environment. Those values are replaced before the text
// is stored, because the console shows it to everyone who may read settings.
//
// A value that only names where the secret comes from (${env:HELIOS_API_KEY})
// is kept: it says how the agent is configured and holds nothing.

const redacted = "[REDACTED]"

var (
	// A YAML key whose name says it holds a secret, and its value.
	secretLine = regexp.MustCompile(`(?i)^(\s*(?:-\s+)?["']?[\w.\-]*(?:password|passwd|secret|token|api[_-]?key|apikey|authorization|credential|private[_-]?key|bearer)[\w.\-]*["']?\s*:\s*)(\S.*)$`)
	// A bearer credential anywhere, whatever key it sits under.
	bearer = regexp.MustCompile(`(?i)(bearer\s+)[^\s"']+`)
	// A HELIOS API key anywhere: hlsk_<8>_<secret>.
	heliosKey = regexp.MustCompile(`hlsk_[A-Za-z0-9]{8}_[A-Za-z0-9_\-]{20,}`)
	// A value that is only a reference to the environment or a file.
	reference = regexp.MustCompile(`^["']?\$\{[^}]+\}["']?\s*(#.*)?$`)
)

// Redact replaces the secret values in a configuration's text.
func Redact(config string) string {
	lines := strings.Split(config, "\n")
	for i, line := range lines {
		if m := secretLine.FindStringSubmatch(line); m != nil {
			value := strings.TrimSpace(m[2])
			// A block or an empty mapping opens nested keys, which are judged
			// line by line themselves; a reference holds no secret.
			if value != "|" && value != ">" && value != "{}" && !reference.MatchString(value) && !strings.Contains(value, "${") {
				line = m[1] + redacted
			}
		}
		line = bearer.ReplaceAllStringFunc(line, func(match string) string {
			scheme := bearer.FindStringSubmatch(match)[1]
			if strings.HasPrefix(match[len(scheme):], "${") {
				return match
			}
			return scheme + redacted
		})
		line = heliosKey.ReplaceAllString(line, redacted)
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}
