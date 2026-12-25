package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/smtp"
	"strings"
	"time"

	"github.com/sirius-io/sirius/internal/netguard"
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

	headers := map[string]string{}
	if secret := channel.Setting("secret_header"); secret != "" {
		headers[secret] = channel.Setting("secret")
	}
	return postJSON(ctx, w.client, "webhook", endpoint, headers, map[string]any{
		"title":       message.Title,
		"body":        message.Body,
		"severity":    message.Severity,
		"url":         message.URL,
		"fingerprint": message.Fingerprint,
		"sent_at":     time.Now().UTC().Format(time.RFC3339),
	})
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

	text := "*" + message.Title + "*\n" + message.Body
	if message.URL != "" {
		text += "\n<" + message.URL + "|Open in SIRIUS>"
	}
	return postJSON(ctx, s.client, "slack", endpoint, nil, map[string]any{"text": text})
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

	body, err := mailText(from, recipients, message, time.Now())
	if err != nil {
		return fmt.Errorf("email: %w", err)
	}

	client, err := e.connect(ctx, host, port, channel)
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
	if _, err := writer.Write(body); err != nil {
		return fmt.Errorf("email: %w", err)
	}
	return writer.Close()
}

// mailText is the message as it goes over the wire.
//
// The title carries names that arrive with the telemetry, so anybody with an
// ingest key writes part of it: a line break in one would start a header of
// their own. The subject is encoded, which also is what makes an Uzbek or
// Russian one legible, and the addresses lose their line breaks.
func mailText(from string, to []string, message Message, at time.Time) ([]byte, error) {
	oneLine := strings.NewReplacer("\r", " ", "\n", " ")
	var out bytes.Buffer
	for _, header := range [][2]string{
		{"From", oneLine.Replace(from)},
		{"To", oneLine.Replace(strings.Join(to, ", "))},
		{"Subject", mime.QEncoding.Encode("utf-8", oneLine.Replace(message.Title))},
		{"Date", at.Format(time.RFC1123Z)},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
		// An alert is not a conversation: no out-of-office answers to it.
		{"Auto-Submitted", "auto-generated"},
	} {
		out.WriteString(header[0] + ": " + header[1] + "\r\n")
	}
	out.WriteString("\r\n")

	text := message.Body
	if message.URL != "" {
		text += "\n\n" + message.URL
	}
	body := quotedprintable.NewWriter(&out)
	if _, err := body.Write([]byte(text + "\n")); err != nil {
		return nil, err
	}
	if err := body.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// smtpsPort is SMTP with TLS from the first byte, where there is no STARTTLS to
// wait for: a plain client and that server each wait for the other to speak.
const smtpsPort = "465"

func (e *EmailSender) connect(ctx context.Context, host, port string, channel Channel) (*smtp.Client, error) {
	addr := net.JoinHostPort(host, port)
	if e.dial != nil {
		return e.dial(addr)
	}

	conn, err := netguard.Dialer(sendTimeout).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	// One bound over the whole conversation: a server that accepts and then
	// says nothing would otherwise hold the evaluation tick for ever.
	_ = conn.SetDeadline(time.Now().Add(sendTimeout))
	tlsConfig := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if port == smtpsPort {
		conn = tls.Client(conn, tlsConfig)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if port == smtpsPort {
		return client, nil
	}
	// STARTTLS where the server offers it. Credentials over a plaintext
	// connection is not a trade worth making silently, so a server that
	// advertises the extension is always upgraded.
	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(tlsConfig); err != nil {
			_ = client.Close()
			return nil, err
		}
	} else if channel.Setting("username") != "" {
		_ = client.Close()
		return nil, fmt.Errorf("%w: this server offers no STARTTLS and a password would cross in clear", ErrPermanent)
	}
	return client, nil
}

// sendTimeout is generous for a chat API or a mail server and short enough that
// a hung connection does not hold an evaluation tick.
const sendTimeout = 30 * time.Second

// timeoutClient bounds a send and keeps it off addresses a channel has no
// business reaching; see netguard.
func timeoutClient(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return netguard.Client(sendTimeout)
}
