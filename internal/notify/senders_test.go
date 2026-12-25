package notify

import (
	"bufio"
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"
	"time"
)

// Telegram and Slack put the credential in the address, and Go puts the address
// in the error, which is stored with the delivery and shown on the console.
func TestATransportErrorDoesNotCarryTheCredential(t *testing.T) {
	const secret = "TOP-SECRET"
	telegram := NewTelegramSender(TelegramOptions{BaseURL: "http://127.0.0.1:1"})
	cases := map[string]struct {
		sender interface {
			Send(context.Context, Channel, Message) error
		}
		channel Channel
	}{
		"telegram": {telegram, Channel{Config: map[string]any{"bot_token": secret, "chat_id": "1"}}},
		"slack":    {NewSlackSender(nil), Channel{Config: map[string]any{"webhook_secret_url": "http://127.0.0.1:1/services/" + secret}}},
		"webhook":  {NewWebhookSender(nil), Channel{Config: map[string]any{"url": "http://127.0.0.1:1/hook?token=" + secret}}},
	}
	for name, c := range cases {
		err := c.sender.Send(context.Background(), c.channel, Message{Title: "t"})
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: err = %v, want a failure without the credential in it", name, err)
		}
		if err != nil && !strings.Contains(err.Error(), "refused") {
			t.Errorf("%s: err = %v, want the reason kept", name, err)
		}
	}
}

func TestARedirectElsewhereIsAPermanentFailureThatSaysSo(t *testing.T) {
	server := httptest.NewServer(http.RedirectHandler("/login", http.StatusFound))
	defer server.Close()
	err := NewWebhookSender(nil).Send(context.Background(), Channel{Config: map[string]any{"url": server.URL}}, Message{})
	if !errors.Is(err, ErrPermanent) || !strings.Contains(err.Error(), "redirects") {
		t.Errorf("err = %v, want a permanent failure naming the redirect", err)
	}
}

func TestMailTextKeepsATitleOutOfTheHeaders(t *testing.T) {
	raw, err := mailText("sirius@example.com", []string{"a@example.com", "b@example.com"}, Message{
		Title: "checkout\r\nBcc: everyone@example.com", Body: "Xatolar o‘sdi — ошибки = 5%", URL: "https://sirius.example.com/x",
	}, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("not a message a mail server can read: %v\n%s", err, raw)
	}
	if parsed.Header.Get("Bcc") != "" {
		t.Errorf("the title added a header:\n%s", raw)
	}
	for _, name := range []string{"Date", "Content-Type"} {
		if parsed.Header.Get(name) == "" {
			t.Errorf("no %s header", name)
		}
	}
	if !strings.Contains(string(raw), "=E2=80=94") {
		t.Errorf("the body is not quoted-printable:\n%s", raw)
	}

	raw, _ = mailText("s@example.com", []string{"a@example.com"}, Message{Title: "Xato ulushi o‘sdi"}, time.Now())
	parsed, _ = mail.ReadMessage(strings.NewReader(string(raw)))
	got, err := new(mime.WordDecoder).DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil || got != "Xato ulushi o‘sdi" {
		t.Errorf("subject reads back as %q (%v)", got, err)
	}
}

func TestEmailTalksToARealServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		reply := func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }
		lines, body, inData := bufio.NewScanner(conn), "", false
		reply("220 test")
		for lines.Scan() {
			switch line := lines.Text(); {
			case inData && line == ".":
				inData = false
				received <- body
				reply("250 stored")
			case inData:
				body += line + "\n"
			case line == "DATA":
				inData = true
				reply("354 go on")
			case line == "QUIT":
				reply("221 bye")
				return
			default:
				reply("250 ok")
			}
		}
	}()

	host, port, _ := net.SplitHostPort(listener.Addr().String())
	err = NewEmailSender().Send(context.Background(), Channel{Config: map[string]any{
		"host": host, "port": port, "from": "sirius@example.com", "to": "a@example.com",
	}}, Message{Title: "Test", Body: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if got := <-received; !strings.Contains(got, "Subject: Test") || !strings.Contains(got, "hello") {
		t.Errorf("the server received:\n%s", got)
	}
}
