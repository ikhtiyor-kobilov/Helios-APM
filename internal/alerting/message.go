package alerting

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/notify"
)

// Rendering. One message per group, assembled here rather than in each channel,
// so what an operator reads on Telegram and what arrives on a webhook say the
// same thing.
//
// The shape is deliberate: what broke, what the numbers are, what probably
// caused it, who is on call, and the buttons. An alert that says only "checkout
// p99 high" sends somebody to a laptop to find out what this message already
// knows.

// Render turns a group into the message that will be delivered.
//
// consoleURL is the base the buttons link to. When it is empty the buttons that
// need a link are dropped rather than rendered as a dead one: a button that
// goes nowhere is worse than no button.
func Render(group Group, notification Notification, consoleURL string, onCall []string, cause string) notify.Message {
	message := notify.Message{
		Severity: string(group.Severity()),
		Title:    prefix(notification, group.Severity()) + " " + group.Title(),
	}

	var b strings.Builder
	for _, alert := range group.Alerts {
		b.WriteString("• ")
		b.WriteString(alert.State.Service)
		if alert.State.Operation != "" {
			b.WriteString(" ")
			b.WriteString(alert.State.Operation)
		}
		if alert.State.Environment != "" {
			b.WriteString(" [")
			b.WriteString(alert.State.Environment)
			b.WriteString("]")
		}
		b.WriteString(": ")
		b.WriteString(alert.State.Summary)
		b.WriteString("\n")
	}

	if notification == NotifyResolved {
		b.WriteString("\nRecovered")
		if lasted := longestFiring(group); lasted > 0 {
			b.WriteString(" after ")
			b.WriteString(roundDuration(lasted).String())
		}
		b.WriteString(".")
	}
	if cause != "" {
		// The RCA summary as it stood when the alert fired. It is the
		// difference between a page that starts an investigation and one that
		// finishes it.
		b.WriteString("\nLikely cause: ")
		b.WriteString(cause)
	}
	if len(onCall) > 0 {
		b.WriteString("\nOn call: ")
		b.WriteString(strings.Join(onCall, ", "))
	}
	if notification == NotifyEscalation {
		b.WriteString("\nNobody has acknowledged this yet.")
	}
	message.Body = strings.TrimRight(b.String(), "\n")

	// A single-alert group carries its fingerprint, which is what the buttons
	// act on. A group of several has no single thing to acknowledge, so it
	// links instead — acknowledging six alerts with one tap is a way to lose
	// five of them.
	if len(group.Alerts) == 1 {
		alert := group.Alerts[0]
		message.Fingerprint = alert.State.Fingerprint
		message.URL = alertURL(consoleURL, alert.State.Fingerprint)
		if notification != NotifyResolved {
			message.Buttons = append(message.Buttons,
				notify.Button{Label: "Acknowledge", Action: notify.ActionAck, Data: alert.State.Fingerprint},
				notify.Button{Label: "Silence 1h", Action: notify.ActionSilence, Data: alert.State.Fingerprint},
			)
		}
		if runbook := runbookOf(alert); runbook != "" {
			message.Body += "\nRunbook: " + runbook
		}
	} else {
		message.URL = strings.TrimRight(consoleURL, "/") + "/alerts"
	}

	if message.URL != "" && consoleURL != "" {
		message.Buttons = append(message.Buttons,
			notify.Button{Label: "Open", Action: notify.ActionOpen, Data: message.URL})
	}
	return message
}

// prefix is the first thing read on a phone's lock screen, so it says the state
// before it says anything else.
func prefix(notification Notification, severity Severity) string {
	if notification == NotifyResolved {
		return "✅ RESOLVED"
	}
	marker := "⚠️"
	if severity == SeverityCritical {
		marker = "🔴"
	}
	if notification == NotifyEscalation {
		return marker + " STILL FIRING"
	}
	return marker + " FIRING"
}

// longestFiring is how long the worst member of the group was firing, measured
// from when it started rather than from when it was last evaluated.
func longestFiring(group Group) time.Duration {
	longest := time.Duration(0)
	for _, alert := range group.Alerts {
		if alert.State.FiringSince == nil {
			continue
		}
		if lasted := alert.State.Since.Sub(*alert.State.FiringSince); lasted > longest {
			longest = lasted
		}
	}
	return longest
}

// runbookOf is filled by the runner from the service registry, through the
// rule's own annotation. It is a function so the lookup stays in one place when
// phase 15 adds incident links beside it.
func runbookOf(alert Alert) string { return alert.Runbook }

func alertURL(consoleURL, fingerprint string) string {
	if consoleURL == "" {
		return ""
	}
	return fmt.Sprintf("%s/alerts?alert=%s", strings.TrimRight(consoleURL, "/"), url.QueryEscape(fingerprint))
}
