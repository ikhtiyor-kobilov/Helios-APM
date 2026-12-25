package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/sirius-io/sirius/internal/netguard"
)

// The two on-call services. Unlike chat, they keep an incident of their own
// that pages, escalates and is closed, so a resolution here is not a second
// message but the same incident closing: both senders key it on DedupKey.

// PagerDutySender sends Events API v2 events to one service's integration.
type PagerDutySender struct {
	client   *http.Client
	endpoint string
}

func NewPagerDutySender(client *http.Client) *PagerDutySender {
	return &PagerDutySender{client: timeoutClient(client), endpoint: "https://events.pagerduty.com/v2/enqueue"}
}

func (p *PagerDutySender) Kind() string { return KindPagerDuty }

func (p *PagerDutySender) Send(ctx context.Context, channel Channel, message Message) error {
	// "routing_key" is caught by the secret redaction: it is the credential.
	key := channel.Setting("routing_key")
	if key == "" {
		return fmt.Errorf("%w: this channel needs a routing_key", ErrPermanent)
	}
	event := map[string]any{
		"routing_key":  key,
		"event_action": "trigger",
		"dedup_key":    message.DedupKey,
	}
	if message.Resolved {
		event["event_action"] = "resolve"
	} else {
		event["payload"] = map[string]any{
			"summary":  message.Title,
			"source":   "sirius",
			"severity": pagerDutySeverity(message.Severity),
			"custom_details": map[string]any{
				"body": message.Body,
			},
		}
		if message.URL != "" {
			event["links"] = []map[string]string{{"href": message.URL, "text": "Open in SIRIUS"}}
		}
	}
	return postJSON(ctx, p.client, "pagerduty", p.endpoint, nil, event)
}

// pagerDutySeverity maps onto the four values the Events API accepts; an
// unknown one would be refused with a 400 and the page lost.
func pagerDutySeverity(severity string) string {
	switch severity {
	case "critical", "warning", "info":
		return severity
	default:
		return "error"
	}
}

// OpsgenieSender creates and closes alerts through the Alert API.
type OpsgenieSender struct {
	client *http.Client
	// base resolves the API host for a region; a test points it at itself.
	base func(region string) string
}

func NewOpsgenieSender(client *http.Client) *OpsgenieSender {
	return &OpsgenieSender{client: timeoutClient(client), base: opsgenieBase}
}

func (o *OpsgenieSender) Kind() string { return KindOpsgenie }

func (o *OpsgenieSender) Send(ctx context.Context, channel Channel, message Message) error {
	key := channel.Setting("api_key")
	if key == "" {
		return fmt.Errorf("%w: this channel needs an api_key", ErrPermanent)
	}
	headers := map[string]string{"Authorization": "GenieKey " + key}
	base := o.base(channel.Setting("region"))

	if message.Resolved {
		endpoint := base + "/v2/alerts/" + url.PathEscape(message.DedupKey) + "/close?identifierType=alias"
		return postJSON(ctx, o.client, "opsgenie", endpoint, headers, map[string]any{"source": "sirius"})
	}
	description := message.Body
	if message.URL != "" {
		description += "\n\n" + message.URL
	}
	return postJSON(ctx, o.client, "opsgenie", base+"/v2/alerts", headers, map[string]any{
		// Opsgenie caps a message at 130 characters and the alias is what
		// dedupes and later closes it.
		"message":     truncate(message.Title, 130),
		"alias":       message.DedupKey,
		"description": truncate(description, 15000),
		"priority":    opsgeniePriority(message.Severity),
		"source":      "sirius",
	})
}

func opsgenieBase(region string) string {
	if region == "eu" {
		return "https://api.eu.opsgenie.com"
	}
	return "https://api.opsgenie.com"
}

func opsgeniePriority(severity string) string {
	switch severity {
	case "critical":
		return "P1"
	case "warning":
		return "P3"
	default:
		return "P5"
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// postJSON sends one JSON request and classifies the answer the way every
// sender here does: a 4xx other than 408 and 429 is a refusal not worth
// retrying.
func postJSON(ctx context.Context, client *http.Client, name, endpoint string, headers map[string]string, body any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("%s: encode: %w", name, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("%s: %w", name, netguard.HideURL(err))
	}
	req.Header.Set("Content-Type", "application/json")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", name, netguard.HideURL(err))
	}
	defer resp.Body.Close()
	return answered(name, resp)
}

// answered turns a response into the outcome of a send. A 4xx other than 408
// and 429 means the receiver understood and refused, so retrying sends the same
// thing to the same objection; a redirect left unfollowed (see netguard.Client)
// is a wrong address, which retrying does not fix either.
func answered(name string, resp *http.Response) error {
	switch code := resp.StatusCode; {
	case code < 300:
		return nil
	case code < 400:
		return fmt.Errorf("%w: %s answered %s: the address redirects elsewhere; use the final address",
			ErrPermanent, name, resp.Status)
	case code < 500 && code != http.StatusRequestTimeout && code != http.StatusTooManyRequests:
		return fmt.Errorf("%w: %s answered %s", ErrPermanent, name, resp.Status)
	default:
		return fmt.Errorf("%s answered %s", name, resp.Status)
	}
}
