package notify

import (
	"strings"
	"testing"
)

func TestRedacted_AWebhookAddressShowsOnlyWhereItGoes(t *testing.T) {
	for raw, want := range map[string]string{
		"https://discord.com/api/webhooks/1/s3cret": "https://discord.com/" + SecretMark,
		"https://example.com/?token=s3cret":         "https://example.com/" + SecretMark,
		"https://user:s3cret@example.com":           "https://example.com/" + SecretMark,
		"https://example.com":                       "https://example.com",
		"s3cret":                                    SecretMark,
	} {
		got := Channel{Kind: KindWebhook, Config: map[string]any{"url": raw}}.Redacted().Setting("url")
		if got != want {
			t.Errorf("%s is shown as %q, want %q", raw, got, want)
		}
	}
}

func TestKeep_FillsInOnlyWhatWasLeftAsShown(t *testing.T) {
	const address = "https://discord.com/api/webhooks/1/s3cret"
	existing := Channel{Kind: KindWebhook, Config: map[string]any{"url": address, "secret": "sig", "note": "x", "tags": []any{"a"}}}

	edited := Channel{Kind: KindWebhook, Config: map[string]any{
		"url": "https://discord.com/" + SecretMark, "secret": "", "note": "", "tags": []any{"b"}}}
	if err := edited.Keep(existing); err != nil {
		t.Fatal(err)
	}
	if edited.Setting("url") != address || edited.Setting("secret") != "sig" {
		t.Errorf("a value left alone was lost: %v", edited.Config)
	}
	if edited.Setting("note") != "" {
		t.Error("a setting that is not a secret cannot be cleared")
	}

	// Half of the hidden address: nothing sensible to store.
	half := Channel{Kind: KindWebhook, Config: map[string]any{"url": "https://discord.com/api/" + SecretMark}}
	if err := half.Keep(existing); err != nil {
		t.Fatal(err)
	}
	if err := half.Check(); err == nil {
		t.Error("an address with the mark in it was accepted")
	}

	other := Channel{Kind: KindSlack, Config: map[string]any{}}
	if err := other.Keep(existing); err != nil || len(other.Config) != 0 {
		t.Errorf("another kind took over %v, %v", other.Config, err)
	}
}

// Whoever may edit a channel could read its password by pointing it at a server
// of their own.
func TestKeep_ASavedPasswordDoesNotFollowToAnotherServer(t *testing.T) {
	existing := Channel{Kind: KindEmail, Config: map[string]any{"host": "smtp.example.com", "password": "hunter2"}}
	moved := func(password string) error {
		return Channel{Kind: KindEmail, Config: map[string]any{"host": "smtp.elsewhere.test", "password": password}}.Keep(existing)
	}
	if moved(SecretMark) == nil || moved("") == nil {
		t.Error("the saved password went to another server")
	}
	if err := moved("typed again"); err != nil {
		t.Errorf("a password typed for the new server: %v", err)
	}
}

func TestCheck_AChannelThatCannotSendIsNotSaved(t *testing.T) {
	for _, c := range []Channel{
		{Kind: KindTelegram, Config: map[string]any{"bot_token": "1:a"}},
		{Kind: KindWebhook, Config: map[string]any{}},
		{Kind: KindWebhook, Config: map[string]any{"url": "file:///etc/passwd"}},
		{Kind: KindSlack, Config: map[string]any{"webhook_secret_url": "hooks.slack.com/x"}},
		{Kind: KindEmail, Config: map[string]any{"host": "smtp.example.com"}},
	} {
		if err := c.Check(); err == nil {
			t.Errorf("%s with %v was accepted", c.Kind, c.Config)
		} else if strings.Contains(err.Error(), "1:a") {
			t.Errorf("the refusal repeats a secret: %v", err)
		}
	}
	for _, c := range []Channel{
		{Kind: KindTelegram, Config: map[string]any{"bot_token": "1:a", "chat_id": float64(-1001)}},
		{Kind: KindWebhook, Config: map[string]any{"url": "http://hooks.internal:9000/x"}},
	} {
		if err := c.Check(); err != nil {
			t.Errorf("%s: %v", c.Kind, err)
		}
	}
}
