// Package rum is real user monitoring: what the people using an application
// lived through, measured in their browser or on their phone, as a classic APM's
// End User Monitoring measures it.
//
// A RUM app is the unit everything hangs on. It names the application (its
// name becomes the service.name of all it sends), says which platform it runs
// on, and carries the public key its agent sends with. That key is not a
// secret — it is printed in every page the app serves — so it can only ever
// write this app's RUM data, from the origins the app lists, at a bounded
// rate. Everything else about RUM follows from that.
package rum

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Platform is where an app runs.
type Platform string

const (
	PlatformWeb     Platform = "web"
	PlatformAndroid Platform = "android"
	PlatformIOS     Platform = "ios"
)

// Valid reports whether p is a platform this build knows.
func (p Platform) Valid() bool {
	return p == PlatformWeb || p == PlatformAndroid || p == PlatformIOS
}

// Mobile reports whether the platform is a phone app.
func (p Platform) Mobile() bool { return p == PlatformAndroid || p == PlatformIOS }

// App is one monitored application.
type App struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Platform Platform `json:"platform"`
	// PublicKey identifies the app to the collector. Public by design.
	PublicKey string `json:"public_key"`
	// AllowedOrigins are the page origins a browser may send from
	// (scheme://host[:port]). Empty means any origin.
	AllowedOrigins []string `json:"allowed_origins"`
	// SampleRate is the share of sessions the agent reports, 0 < r <= 1. It
	// is applied in the browser, per session, so a sampled session is whole.
	SampleRate float64 `json:"sample_rate"`
	Enabled    bool    `json:"enabled"`
	// Console marks the one web app the HELIOS console reports its own use to.
	Console   bool      `json:"console"`
	CreatedAt time.Time `json:"created_at"`
	CreatedBy string    `json:"created_by"`
}

// KeyPrefix starts every public key, so one found in a page or a log is
// recognisable for what it is.
const KeyPrefix = "hrum_"

const keyAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// NewKey returns a fresh public key: the prefix and 24 base62 characters,
// about 143 bits — enough that keys are never guessed, since a guessed key
// would let somebody write into an app they found by chance.
func NewKey() (string, error) {
	var b strings.Builder
	b.WriteString(KeyPrefix)
	max := big.NewInt(int64(len(keyAlphabet)))
	for range 24 {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("rum: key: %w", err)
		}
		b.WriteByte(keyAlphabet[n.Int64()])
	}
	return b.String(), nil
}

// LooksLikeKey reports whether s has the shape of a public key, so a request
// carrying something else is refused without a lookup.
func LooksLikeKey(s string) bool {
	if len(s) != len(KeyPrefix)+24 || !strings.HasPrefix(s, KeyPrefix) {
		return false
	}
	for _, c := range s[len(KeyPrefix):] {
		if !strings.ContainsRune(keyAlphabet, c) {
			return false
		}
	}
	return true
}

// MaxOrigins bounds the allow-list; an app served from more places than this
// is better left open.
const MaxOrigins = 50

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Normalize checks an app as a person typed it and puts it in its stored
// form: a trimmed name, a known platform, origins as scheme://host[:port],
// and a sample rate in (0, 1] (zero is read as "not set" and becomes 1).
func (a *App) Normalize() error {
	a.Name = strings.TrimSpace(a.Name)
	if !namePattern.MatchString(a.Name) {
		return fmt.Errorf("name must be 1-64 letters, digits, '.', '_' or '-', starting with a letter or digit")
	}
	if !a.Platform.Valid() {
		return fmt.Errorf("platform must be web, android or ios")
	}
	if a.SampleRate == 0 {
		a.SampleRate = 1
	}
	if a.SampleRate < 0 || a.SampleRate > 1 {
		return fmt.Errorf("sample_rate must be greater than 0 and at most 1")
	}
	if a.Platform.Mobile() {
		// A phone app sends no Origin; a list would be checked against nothing.
		a.AllowedOrigins = nil
		// The rate is the agent's to apply, and the OpenTelemetry mobile SDKs
		// take theirs from their own configuration.
	}
	if a.Console && a.Platform != PlatformWeb {
		return fmt.Errorf("only a web app can monitor the console")
	}
	origins := make([]string, 0, len(a.AllowedOrigins))
	for _, raw := range a.AllowedOrigins {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		origin, err := NormalizeOrigin(raw)
		if err != nil {
			return err
		}
		if !contains(origins, origin) {
			origins = append(origins, origin)
		}
	}
	if len(origins) > MaxOrigins {
		return fmt.Errorf("at most %d allowed origins", MaxOrigins)
	}
	a.AllowedOrigins = origins
	return nil
}

// NormalizeOrigin turns "https://Shop.example.com/" into
// "https://shop.example.com", the form a browser sends in Origin.
func NormalizeOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("origin %q must be an http or https origin such as https://shop.example.com", raw)
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("origin %q must be scheme and host only, without a path", raw)
	}
	host := strings.ToLower(u.Host)
	// The browser leaves the default port out of Origin, so a stored one
	// would never match.
	if u.Scheme == "https" {
		host = strings.TrimSuffix(host, ":443")
	} else {
		host = strings.TrimSuffix(host, ":80")
	}
	return u.Scheme + "://" + host, nil
}

// OriginAllowed reports whether a request with this Origin header may write
// to the app. A request without one (a phone, a server) is not a browser on
// another site, which is the only thing the list guards against.
func (a App) OriginAllowed(origin string) bool {
	if origin == "" || len(a.AllowedOrigins) == 0 {
		return true
	}
	return contains(a.AllowedOrigins, strings.ToLower(origin))
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
