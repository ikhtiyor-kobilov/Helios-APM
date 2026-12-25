// Package notify delivers a rendered message to the channels an operator
// configured.
//
// It knows nothing about alerts. It is handed a title, a body, a severity and
// a set of buttons, and its job is to get them onto a phone. Keeping the two
// apart is what lets the alerting package stay pure and testable, and what
// makes a second producer of messages — a deploy notice, an SLO burn — a caller
// rather than a change here.
package notify

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// Channel kinds.
const (
	KindTelegram = "telegram"
	KindWebhook  = "webhook"
	KindSlack    = "slack"
	KindEmail    = "email"
	// The on-call services: an alert there is an incident that pages and is
	// closed when this one resolves.
	KindPagerDuty = "pagerduty"
	KindOpsgenie  = "opsgenie"
)

// Channel is one configured destination.
type Channel struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Config is kind-specific: a bot token and a chat id, a webhook URL, an
	// SMTP server. It is never returned by the API as it stands — see
	// Redacted.
	Config    map[string]any `json:"-"`
	Enabled   bool           `json:"enabled"`
	CreatedAt time.Time      `json:"created_at"`
}

// Setting reads a string from the config. Numbers are accepted where a string
// is expected, because a chat id typed into JSON arrives as a number about half
// the time and refusing it would be pedantry with a support cost.
func (c Channel) Setting(key string) string {
	switch value := c.Config[key].(type) {
	case string:
		return strings.TrimSpace(value)
	case float64:
		// A chat id is an integer, and JSON gives it back as a float. 'f' with
		// -1 precision prints the shortest form that round-trips, so
		// -1001234567890 does not arrive as "-1.00123456789e+12".
		return strconv.FormatFloat(value, 'f', -1, 64)
	case bool:
		if value {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

// secretKeys are the config entries that must never leave the process. The
// list is deny-by-name rather than allow-by-name because a new channel kind
// adding a secret must fail closed, and a name containing "token" or "password"
// is the convention every one of them follows.
var secretKeys = []string{"token", "password", "secret", "key"}

// SecretMark stands for a value the API holds and does not show.
const SecretMark = "•••••"

// Redacted returns a copy safe to serialise. Secrets become a fixed marker
// rather than being dropped, so the console can show that one is set without
// showing what it is.
func (c Channel) Redacted() Channel {
	redacted := make(map[string]any, len(c.Config))
	for key, value := range c.Config {
		if isSecret(key) {
			if value != nil && value != "" {
				redacted[key] = SecretMark
			}
			continue
		}
		if text, ok := value.(string); ok && key == "url" {
			value = maskURL(text)
		}
		redacted[key] = value
	}
	c.Config = redacted
	return c
}

// maskURL keeps where a webhook goes and hides the rest. Most services that
// take one put the credential in its path or query, so an address read off the
// channel list is a way to post into somebody's chat.
func maskURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return SecretMark
	}
	where := parsed.Scheme + "://" + parsed.Host
	if parsed.User == nil && parsed.RawQuery == "" && strings.Trim(parsed.Path, "/") == "" {
		return where + parsed.Path
	}
	return where + "/" + SecretMark
}

// requiredSettings is what each kind cannot send without.
var requiredSettings = map[string][]string{
	KindTelegram:  {"bot_token", "chat_id"},
	KindWebhook:   {"url"},
	KindSlack:     {"webhook_secret_url"},
	KindEmail:     {"host", "from", "to"},
	KindPagerDuty: {"routing_key"},
	KindOpsgenie:  {"api_key"},
}

// Keep fills in what an edit left as it was shown: a value sent back as
// Redacted gave it, a secret left empty, a setting not sent at all. The two
// channels have to be of one kind, since another kind's settings mean nothing.
func (c Channel) Keep(existing Channel) error {
	if c.Kind != existing.Kind {
		return nil
	}
	shown := existing.Redacted().Config
	passwordKept := false
	for key, value := range existing.Config {
		incoming, sent := c.Config[key]
		if !sent || reflect.DeepEqual(incoming, shown[key]) || (incoming == "" && isSecret(key)) {
			c.Config[key] = value
			passwordKept = passwordKept || key == "password" && value != ""
		}
	}
	// The saved password goes to whichever server is named here, so naming
	// another one would hand it over to somebody who was never shown it.
	if passwordKept && c.Setting("host") != existing.Setting("host") {
		return errors.New("the server has changed: type its password, the saved one is for the old server")
	}
	return nil
}

// Check reports what keeps a channel from ever sending anything.
func (c Channel) Check() error {
	for _, key := range requiredSettings[c.Kind] {
		if c.Setting(key) == "" {
			return fmt.Errorf("a %s channel needs %s", c.Kind, key)
		}
	}
	for key, value := range c.Config {
		if text, ok := value.(string); ok && strings.Contains(text, SecretMark) {
			return fmt.Errorf("%s has to be typed in full: part of it is hidden here", key)
		}
	}
	for _, key := range []string{"url", "webhook_secret_url"} {
		raw := c.Setting(key)
		if raw == "" {
			continue
		}
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return fmt.Errorf("%s must be an http:// or https:// address", key)
		}
	}
	return nil
}

func isSecret(key string) bool {
	lower := strings.ToLower(key)
	for _, needle := range secretKeys {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

// Action is what a button does when somebody taps it.
type Action string

const (
	// ActionAck marks the alert as taken. It stops escalation and nothing
	// else: acknowledging a problem does not fix it.
	ActionAck Action = "ack"
	// ActionSilence suppresses this alert for an hour.
	ActionSilence Action = "silence"
	// ActionOpen is a link into the console, handled by the phone rather than
	// by SIRIUS.
	ActionOpen Action = "open"
)

// Button is one inline control. Only Telegram renders these today; the other
// channels put the URL in their body.
type Button struct {
	Label  string
	Action Action
	// Data is the fingerprint the action applies to, or the URL for ActionOpen.
	Data string
}

// Message is what a channel delivers.
type Message struct {
	// Title says where and what is wrong on its own: it is all a lock screen,
	// a mail subject or an incident list shows.
	Title    string
	Body     string
	Severity string
	// URL is where the console shows this. Every channel includes it: a
	// notification nobody can act on from is a notification that wastes a trip
	// to a laptop.
	URL         string
	Fingerprint string
	// DedupKey names the notification across its firing and its resolution,
	// even for a group with no single fingerprint. The on-call services key
	// their incident on it, so the resolution closes the page it opened.
	DedupKey string
	// Resolved says this is the all-clear. Chat channels only show it; the
	// on-call services close their incident instead of opening another.
	Resolved bool
	Buttons  []Button
}

// Quote marks lines as read from telemetry rather than said by SIRIUS, the way
// a mail and Slack mark a quotation.
func Quote(lines []string) []string {
	var quoted []string
	for _, line := range lines {
		if line != "" {
			quoted = append(quoted, "> "+line)
		}
	}
	return quoted
}

// Sender delivers to one kind of channel.
type Sender interface {
	Kind() string
	Send(ctx context.Context, channel Channel, message Message) error
}

// Delivery is one attempt, recorded so a failure is visible. A notification
// that failed silently is indistinguishable from one nobody read.
type Delivery struct {
	ID           int64      `json:"id"`
	ChannelID    int64      `json:"channel_id"`
	Fingerprint  string     `json:"fingerprint,omitempty"`
	GroupKey     string     `json:"group_key,omitempty"`
	Notification string     `json:"notification"`
	Status       string     `json:"status"`
	Attempts     int        `json:"attempts"`
	LastError    string     `json:"last_error,omitempty"`
	Payload      string     `json:"payload,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	DeliveredAt  *time.Time `json:"delivered_at,omitempty"`
}

// Delivery statuses.
const (
	StatusSent   = "sent"
	StatusFailed = "failed"
)

// Recorder stores delivery attempts. It has no error that the caller acts on,
// for the same reason the audit sink does not: a notification is not worth
// failing because its receipt could not be written.
type Recorder interface {
	RecordDelivery(ctx context.Context, d Delivery) error
}
