package notify_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/notify"
)

type recordingRecorder struct {
	mu         sync.Mutex
	deliveries []notify.Delivery
}

func (r *recordingRecorder) RecordDelivery(_ context.Context, d notify.Delivery) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deliveries = append(r.deliveries, d)
	return nil
}

func (r *recordingRecorder) all() []notify.Delivery {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]notify.Delivery(nil), r.deliveries...)
}

// flakySender fails a given number of times before succeeding.
type flakySender struct {
	kind     string
	failures int
	calls    int
	err      error
}

func (f *flakySender) Kind() string { return f.kind }

func (f *flakySender) Send(context.Context, notify.Channel, notify.Message) error {
	f.calls++
	if f.calls <= f.failures {
		if f.err != nil {
			return f.err
		}
		return errors.New("temporary")
	}
	return nil
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func dispatcher(t *testing.T, sender notify.Sender, recorder notify.Recorder) *notify.Dispatcher {
	t.Helper()
	return notify.NewDispatcher(notify.DispatcherOptions{
		Senders: []notify.Sender{sender}, Recorder: recorder, Logger: quietLogger(),
		Sleep: func(time.Duration) {}, // the tests do not wait real seconds
	})
}

func channel(kind string) notify.Channel {
	return notify.Channel{ID: 1, Name: "ops", Kind: kind, Enabled: true}
}

func TestDispatcherRetriesAndRecordsTheAttempt(t *testing.T) {
	sender := &flakySender{kind: "webhook", failures: 2}
	recorder := &recordingRecorder{}

	err := dispatcher(t, sender, recorder).Dispatch(context.Background(),
		[]notify.Channel{channel("webhook")}, notify.Message{Title: "boom"}, "firing", "")
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if sender.calls != 3 {
		t.Errorf("sent %d times, want three attempts before success", sender.calls)
	}

	deliveries := recorder.all()
	if len(deliveries) != 1 || deliveries[0].Status != notify.StatusSent {
		t.Fatalf("deliveries = %+v, want one recorded as sent", deliveries)
	}
	if deliveries[0].Attempts != 3 {
		t.Errorf("attempts = %d, want the number it actually took", deliveries[0].Attempts)
	}
}

func TestDispatcherDoesNotRetryAPermanentRefusal(t *testing.T) {
	sender := &flakySender{kind: "telegram", failures: 5, err: notify.ErrPermanent}
	recorder := &recordingRecorder{}

	err := dispatcher(t, sender, recorder).Dispatch(context.Background(),
		[]notify.Channel{channel("telegram")}, notify.Message{Title: "boom"}, "firing", "")
	if err == nil {
		t.Fatal("Dispatch reported success for a permanent failure")
	}
	if sender.calls != 1 {
		t.Errorf("sent %d times; a wrong token does not become right on the third try", sender.calls)
	}
	if got := recorder.all(); len(got) != 1 || got[0].Status != notify.StatusFailed || got[0].LastError == "" {
		t.Errorf("delivery = %+v, want a recorded failure carrying the reason", got)
	}
}

func TestDispatcherKeepsGoingWhenOneChannelIsDown(t *testing.T) {
	failing := &flakySender{kind: "webhook", failures: 99, err: notify.ErrPermanent}
	working := &flakySender{kind: "slack"}
	recorder := &recordingRecorder{}

	d := notify.NewDispatcher(notify.DispatcherOptions{
		Senders: []notify.Sender{failing, working}, Recorder: recorder,
		Logger: quietLogger(), Sleep: func(time.Duration) {},
	})
	err := d.Dispatch(context.Background(),
		[]notify.Channel{channel("webhook"), {ID: 2, Name: "chat", Kind: "slack", Enabled: true}},
		notify.Message{Title: "boom"}, "firing", "")

	if err == nil {
		t.Error("the failure was not reported")
	}
	if working.calls != 1 {
		t.Error("the working channel was skipped: configuring two is how one being down is survivable")
	}
}

func TestDispatcherSkipsDisabledChannels(t *testing.T) {
	sender := &flakySender{kind: "webhook"}
	disabled := channel("webhook")
	disabled.Enabled = false

	if err := dispatcher(t, sender, nil).Dispatch(context.Background(),
		[]notify.Channel{disabled}, notify.Message{}, "firing", ""); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if sender.calls != 0 {
		t.Error("a disabled channel was delivered to")
	}
}

func TestChannelRedactsItsSecrets(t *testing.T) {
	c := notify.Channel{Config: map[string]any{
		"bot_token": "12345:secret", "chat_id": "-1001", "password": "hunter2", "host": "smtp.example.com",
	}}

	redacted := c.Redacted()
	if redacted.Config["bot_token"] == "12345:secret" || redacted.Config["password"] == "hunter2" {
		t.Fatalf("secrets survived redaction: %+v", redacted.Config)
	}
	if redacted.Config["bot_token"] == nil {
		t.Error("a set secret must still show as set, or the console cannot tell it apart from an empty one")
	}
	if redacted.Config["chat_id"] != "-1001" || redacted.Config["host"] != "smtp.example.com" {
		t.Errorf("non-secret settings were redacted: %+v", redacted.Config)
	}
}

func TestChannelSettingReadsANumericChatID(t *testing.T) {
	c := notify.Channel{Config: map[string]any{"chat_id": float64(-1001234567890)}}
	if got := c.Setting("chat_id"); got != "-1001234567890" {
		t.Errorf("chat_id = %q, want the integer JSON gave back as a float", got)
	}
}

// --- telegram ---------------------------------------------------------------

func TestTelegramSendsTextAndButtons(t *testing.T) {
	var captured map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/sendMessage") {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &captured)
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()

	sender := notify.NewTelegramSender(notify.TelegramOptions{BaseURL: server.URL, Client: server.Client()})
	err := sender.Send(context.Background(),
		notify.Channel{Kind: "telegram", Enabled: true, Config: map[string]any{
			"bot_token": "123:abc", "chat_id": "-1001",
		}},
		notify.Message{
			Title: "checkout p99", Body: "900ms, threshold 500ms", Fingerprint: "abcd1234",
			Buttons: []notify.Button{
				{Label: "Acknowledge", Action: notify.ActionAck, Data: "abcd1234"},
				{Label: "Open", Action: notify.ActionOpen, Data: "https://sirius.example/alerts/abcd1234"},
			},
		})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	if captured["chat_id"] != "-1001" {
		t.Errorf("chat_id = %v", captured["chat_id"])
	}
	if text, _ := captured["text"].(string); !strings.Contains(text, "checkout p99") {
		t.Errorf("text = %q, want the title in it", text)
	}
	markup, ok := captured["reply_markup"].(map[string]any)
	if !ok {
		t.Fatalf("no inline keyboard in %v", captured)
	}
	rows, _ := markup["inline_keyboard"].([]any)
	if len(rows) != 2 {
		t.Fatalf("keyboard = %v, want the actions on one row and the links on the next", markup)
	}
	actions, _ := rows[0].([]any)
	links, _ := rows[1].([]any)
	buttons := append(actions, links...)
	if len(buttons) != 2 {
		t.Fatalf("%d buttons, want both", len(buttons))
	}
	ack, _ := buttons[0].(map[string]any)
	if ack["callback_data"] != "ack:abcd1234" {
		t.Errorf("callback data = %v, want the action and the fingerprint", ack["callback_data"])
	}
	if len(ack["callback_data"].(string)) > 64 {
		t.Error("callback data exceeds Telegram's 64-byte limit")
	}
	open, _ := buttons[1].(map[string]any)
	if open["url"] == nil {
		t.Error("Open must be a URL button the phone handles itself")
	}
}

func TestTelegramTreatsAWrongTokenAsPermanent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":401,"description":"Unauthorized"}`))
	}))
	defer server.Close()

	sender := notify.NewTelegramSender(notify.TelegramOptions{BaseURL: server.URL, Client: server.Client()})
	err := sender.Send(context.Background(),
		notify.Channel{Kind: "telegram", Config: map[string]any{"bot_token": "wrong", "chat_id": "1"}},
		notify.Message{Title: "boom"})

	if !errors.Is(err, notify.ErrPermanent) {
		t.Fatalf("error = %v, want a permanent failure so it is not retried per alert", err)
	}
}

func TestTelegramRefusesAChannelWithNoChat(t *testing.T) {
	sender := notify.NewTelegramSender(notify.TelegramOptions{BaseURL: "http://127.0.0.1:1"})
	err := sender.Send(context.Background(), notify.Channel{Kind: "telegram"}, notify.Message{})
	if !errors.Is(err, notify.ErrPermanent) {
		t.Errorf("error = %v, want a permanent failure naming what is missing", err)
	}
}

// --- webhook ----------------------------------------------------------------

func TestWebhookPostsAFlatStablePayload(t *testing.T) {
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &payload)
		if got := r.Header.Get("X-Token"); got != "shh" {
			t.Errorf("secret header = %q", got)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	sender := notify.NewWebhookSender(server.Client())
	err := sender.Send(context.Background(),
		notify.Channel{Kind: "webhook", Config: map[string]any{
			"url": server.URL, "secret_header": "X-Token", "secret": "shh",
		}},
		notify.Message{Title: "checkout p99", Body: "900ms", Severity: "critical",
			URL: "https://sirius.example/alerts/abcd", Fingerprint: "abcd"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	for _, key := range []string{"title", "body", "severity", "url", "fingerprint", "sent_at"} {
		if _, ok := payload[key]; !ok {
			t.Errorf("payload has no %q; whatever consumes this cannot change this code", key)
		}
	}
}

func TestWebhookDoesNotRetryARefusal(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	err := notify.NewWebhookSender(server.Client()).Send(context.Background(),
		notify.Channel{Kind: "webhook", Config: map[string]any{"url": server.URL}}, notify.Message{})
	if !errors.Is(err, notify.ErrPermanent) {
		t.Errorf("error = %v, want permanent: the receiver understood and refused", err)
	}
}

func TestWebhookRetriesAServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()

	err := notify.NewWebhookSender(server.Client()).Send(context.Background(),
		notify.Channel{Kind: "webhook", Config: map[string]any{"url": server.URL}}, notify.Message{})
	if err == nil || errors.Is(err, notify.ErrPermanent) {
		t.Errorf("error = %v, want a retryable failure", err)
	}
}

type tapped struct{ acknowledged string }

func (h *tapped) Acknowledge(_ context.Context, fingerprint, _ string) error {
	h.acknowledged = fingerprint
	return nil
}
func (h *tapped) Silence(context.Context, string, string, time.Duration) error { return nil }

func TestTelegramTapAnswersInTheChatsLanguageAndKeepsTheLinks(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var edited map[string]any
	served := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/getUpdates") && !served:
			served = true
			_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":1,"callback_query":{"id":"q","from":{"username":"ali"},"data":"ack:abcd",
				"message":{"message_id":7,"chat":{"id":-1},"text":"checkout","entities":[{"type":"bold","offset":0,"length":8}],
				"reply_markup":{"inline_keyboard":[[{"text":"Ack","callback_data":"ack:abcd"}],[{"text":"Trace","url":"https://x/t"}]]}}}}]}`))
			return
		case strings.HasSuffix(r.URL.Path, "/editMessageText"):
			_ = json.Unmarshal(body, &edited)
			cancel()
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
	}))
	defer server.Close()

	handler := &tapped{}
	sender := notify.NewTelegramSender(notify.TelegramOptions{BaseURL: server.URL, Client: server.Client()})
	notify.NewTelegramPoller(sender, notify.Channel{Config: map[string]any{"bot_token": "1:a"}}, handler, nil,
		func(context.Context) string { return "uz" }).Run(ctx)

	if handler.acknowledged != "abcd" {
		t.Fatalf("acknowledged %q", handler.acknowledged)
	}
	if edited["text"] != "checkout\n\nali bu bilan shugʻullanyapti" || edited["entities"] == nil {
		t.Errorf("edit = %v, want the notice in Uzbek and the formatting kept", edited)
	}
	raw, _ := json.Marshal(edited["reply_markup"])
	if got := string(raw); !strings.Contains(got, "https://x/t") || strings.Contains(got, "ack:abcd") {
		t.Errorf("keyboard after the tap = %s, want only the link", got)
	}
}

func TestTelegramRingsOnlyForACriticalAlertThatIsStillOn(t *testing.T) {
	var captured map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured = nil
		_ = json.NewDecoder(r.Body).Decode(&captured)
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()
	sender := notify.NewTelegramSender(notify.TelegramOptions{BaseURL: server.URL, Client: server.Client()})
	channel := notify.Channel{Config: map[string]any{"bot_token": "1:a", "chat_id": "1"}}

	for _, tc := range []struct {
		message notify.Message
		silent  bool
	}{
		{notify.Message{Severity: "critical"}, false},
		{notify.Message{Severity: "critical", Resolved: true}, true},
		{notify.Message{Severity: "warning"}, true},
		{notify.Message{}, false}, // the channel test
	} {
		tc.message.Body = "Limit: 5%\n\n> Error: `GET /a<b>` & more\n> Text: a: b\n\nCheck the data, orders: refuses it"
		if err := sender.Send(context.Background(), channel, tc.message); err != nil {
			t.Fatal(err)
		}
		if captured["disable_notification"] != tc.silent {
			t.Errorf("%+v: silent = %v", tc.message, captured["disable_notification"])
		}
		if text, _ := captured["text"].(string); !strings.HasSuffix(text, "<b>Limit:</b> 5%\n\n<blockquote><b>Error:</b> <code>GET /a&lt;b&gt;</code> &amp; more\n<b>Text:</b> a: b</blockquote>\n\nCheck the data, orders: refuses it") {
			t.Errorf("text = %q, want labels, code and the quote set apart and everything escaped", text)
		}
	}
}
