package playbook

import (
	"regexp"
	"strings"

	"github.com/helios-io/helios/internal/model"
)

// What a network failure was, in words.
//
// A runtime reports a failed connection by the operating system's code:
// `connect ECONNREFUSED 10.0.3.9:4000`, `getaddrinfo ENOTFOUND api`, Go's
// `connect: connection refused`. Each code has one meaning — a refused
// connection is the other host answering that nothing listens on that port —
// so it can be said plainly, with the address and the name the failure itself
// recorded. Nothing is filled in: no address recorded, none said.
//
// The words are in the catalogues under `say.failure.<code>`; `.at` is the
// same sentence with the address the name resolved to.

// netFailures are tried in order; each matches the type or the message, by the
// needles of adviceRules.
var netFailures = []struct {
	code  string
	needs []string
	// byHost: the sentence is about a name that did not resolve, not about
	// a connection to an address.
	byHost bool
}{
	{code: "refused", needs: []string{"econnrefused", "connection refused"}},
	{code: "not_found", needs: []string{"^enotfound", "no such host", "name or service not known", "nodename nor servname", "unknownhostexception"}, byHost: true},
	{code: "dns_timeout", needs: []string{"eai_again", "temporary failure in name resolution"}, byHost: true},
	{code: "reset", needs: []string{"econnreset", "connection reset by peer"}},
	// Only a connect: `read ETIMEDOUT` is a socket that went quiet after the
	// connection was made, which is a timeout, not a connection that failed.
	{code: "connect_timeout", needs: []string{"connect etimedout"}},
	{code: "unreachable", needs: []string{"ehostunreach", "enetunreach", "no route to host", "network is unreachable"}},
	{code: "closed", needs: []string{"^epipe", "broken pipe"}},
}

var (
	// An IPv4 address and port, as Node and Go print them.
	addressPattern = regexp.MustCompile(`\b(\d{1,3}(?:\.\d{1,3}){3}:\d{1,5})\b`)
	// urllib3, under requests: HTTPConnectionPool(host='api', port=4000).
	poolPattern = regexp.MustCompile(`host='([^']+)', port=(\d{1,5})`)
	// The name a lookup was for: Node's `getaddrinfo ENOTFOUND api`, Go's
	// `lookup api on 127.0.0.11:53`.
	hostPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(?:ENOTFOUND|EAI_AGAIN)\s+([A-Za-z0-9._-]+)`),
		regexp.MustCompile(`\blookup\s+([A-Za-z0-9._-]+)`),
	}
)

// PlainFailure says what a failure was, or nil when it names no network code.
// message is the row's shape, sample its real message (empty when the shape
// hid nothing), target what a client span called (`api:4000/path`).
func PlainFailure(errType, message, sample, target string) *model.Phrase {
	real := sample
	if real == "" {
		real = message
	}
	text := strings.ToLower(errType + " " + real)
	for _, failure := range netFailures {
		for _, needle := range failure.needs {
			if !mentions(text, needle) {
				continue
			}
			if failure.byHost {
				return model.Say("say.failure."+failure.code, "host", lookedUp(real, target))
			}
			return connection(failure.code, real, target)
		}
	}
	return nil
}

// connection is a sentence about one connection: who was called, as the span
// named it, and the address that answered when it differs.
func connection(code, real, target string) *model.Phrase {
	called := hostPort(target)
	if called == "" {
		if m := poolPattern.FindStringSubmatch(real); m != nil {
			called = m[1] + ":" + m[2]
		}
	}
	address := ""
	if m := addressPattern.FindStringSubmatch(real); m != nil {
		address = m[1]
	}
	switch {
	case called != "" && address != "" && called != address:
		return model.Say("say.failure."+code+".at", "target", called, "address", address)
	case called != "":
		return model.Say("say.failure."+code, "target", called)
	case address != "":
		return model.Say("say.failure."+code, "target", address)
	}
	return model.Say("say.failure."+code, "target", "@say.failure.peer")
}

// lookedUp is the name a failed lookup was for: from the message, else the
// host the span called.
func lookedUp(real, target string) string {
	for _, pattern := range hostPatterns {
		if m := pattern.FindStringSubmatch(real); m != nil {
			return m[1]
		}
	}
	if host, _, found := strings.Cut(hostPort(target), ":"); found || host != "" {
		return host
	}
	return "@say.failure.peer"
}

// hostPort is a target's `host:port`, without the path.
func hostPort(target string) string {
	host, _, _ := strings.Cut(target, "/")
	return host
}
