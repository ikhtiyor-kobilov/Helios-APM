package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/smtp"
	"strings"
	"time"
)

// The three channels that share one path: a rendered message, one request, one
// receipt. Telegram is separate because it also reads taps back; these only
// ever send.

// WebhookSender posts the message as JSON to a URL.
//
// It is the escape hatch: an installation with its own paging system, a chat
// tool nobody here has heard of, or a script that opens a ticket. The payload
// is deliberately flat and stable, because whatever consumes it was written by
// somebody who cannot change this code.
type WebhookSender struct{ client *http.Client }

func NewWebhookSender(client *http.Client) *WebhookSender {
	return &WebhookSender{client: timeoutClient(client)}
}

func (w *WebhookSender) Kind() string { return KindWebhook }

func (w *WebhookSender) Send(ctx context.Context, channel Channel, message Message) error {
	endpoint := channel.Setting("url")
	if endpoint == "" {
		return fmt.Errorf("%w: this channel needs a url", ErrPermanent)
	}

	payload, err := json.Marshal(map[string]any{
		"title":       message.Title,
		"body":        message.Text(),
		"severity":    message.Severity,
		"url":         message.URL,
		"fingerprint": message.Fingerprint,
		"sent_at":     time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("webhook: encode: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("webhook: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if secret := channel.Setting("secret_header"); secret != "" {
		req.Header.Set(secret, channel.Setting("secret"))
	}

	resp, err := w.client.Do(req)
	if err != nil {
		return fmt.Errorf("webhook: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		// 4xx other than 408 and 429 means the receiver understood and
		// refused; retrying sends the same thing to the same objection.
		if resp.StatusCode < 500 && resp.StatusCode != http.StatusRequestTimeout &&
			resp.StatusCode != http.StatusTooManyRequests {
			return fmt.Errorf("%w: webhook answered %s", ErrPermanent, resp.Status)
		}
		return fmt.Errorf("webhook answered %s", resp.Status)
	}
	return nil
}

// SlackSender posts to an incoming webhook.
//
// Slack's own webhook URL is the credential, so the config key is named to be
// caught by the secret redaction: "webhook_secret_url" rather than "url".
type SlackSender struct{ client *http.Client }

func NewSlackSender(client *http.Client) *SlackSender {
	return &SlackSender{client: timeoutClient(client)}
}

func (s *SlackSender) Kind() string { return KindSlack }

func (s *SlackSender) Send(ctx context.Context, channel Channel, message Message) error {
	endpoint := channel.Setting("webhook_secret_url")
	if endpoint == "" {
		return fmt.Errorf("%w: this channel needs a webhook_secret_url", ErrPermanent)
	}

	text := "*" + message.Title + "*\n" + message.Text()
	if message.URL != "" {
		text += "\n<" + message.URL + "|Open in HELIOS>"
	}
	payload, err := json.Marshal(map[string]any{"text": text})
	if err != nil {
		return fmt.Errorf("slack: encode: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("slack: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("slack: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			return fmt.Errorf("%w: slack answered %s", ErrPermanent, resp.Status)
		}
		return fmt.Errorf("slack answered %s", resp.Status)
	}
	return nil
}

// EmailSender delivers over SMTP.
//
// Email is the channel of last resort — it is slow, it is filtered, and nobody
// wakes up for it — but it is also the only one every organisation already has,
// so it is here.
type EmailSender struct {
	dial func(addr string) (*smtp.Client, error)
}

func NewEmailSender() *EmailSender { return &EmailSender{} }

func (e *EmailSender) Kind() string { return KindEmail }

func (e *EmailSender) Send(ctx context.Context, channel Channel, message Message) error {
	host := channel.Setting("host")
	from := channel.Setting("from")
	to := channel.Setting("to")
	if host == "" || from == "" || to == "" {
		return fmt.Errorf("%w: this channel needs host, from and to", ErrPermanent)
	}
	port := channel.Setting("port")
	if port == "" {
		port = "587"
	}

	recipients := strings.Split(to, ",")
	for i := range recipients {
		recipients[i] = strings.TrimSpace(recipients[i])
	}

	body := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\n\r\n%s\r\n\r\n%s\r\n",
		from, strings.Join(recipients, ", "), message.Title, message.Text(), message.URL)

	client, err := e.connect(net.JoinHostPort(host, port), host, channel)
	if err != nil {
		return fmt.Errorf("email: %w", err)
	}
	defer func() { _ = client.Quit() }()

	if user := channel.Setting("username"); user != "" {
		if err := client.Auth(smtp.PlainAuth("", user, channel.Setting("password"), host)); err != nil {
			return fmt.Errorf("%w: email: %v", ErrPermanent, err)
		}
	}
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("email: %w", err)
	}
	for _, recipient := range recipients {
		if err := client.Rcpt(recipient); err != nil {
			return fmt.Errorf("email: %s: %w", recipient, err)
		}
	}

	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("email: %w", err)
	}
	if _, err := writer.Write([]byte(body)); err != nil {
		return fmt.Errorf("email: %w", err)
	}
	return writer.Close()
}

func (e *EmailSender) connect(addr, host string, channel Channel) (*smtp.Client, error) {
	if e.dial != nil {
		return e.dial(addr)
	}

	client, err := smtp.Dial(addr)
	if err != nil {
		return nil, err
	}
	// STARTTLS where the server offers it. Credentials over a plaintext
	// connection is not a trade worth making silently, so a server that
	// advertises the extension is always upgraded.
	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			_ = client.Close()
			return nil, err
		}
	} else if channel.Setting("username") != "" {
		_ = client.Close()
		return nil, fmt.Errorf("%w: this server offers no STARTTLS and a password would cross in clear", ErrPermanent)
	}
	return client, nil
}

// timeoutClient bounds a send. Thirty seconds is generous for a chat API and
// short enough that a hung connection does not hold an evaluation tick.
func timeoutClient(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return &http.Client{Timeout: 30 * time.Second}
}
