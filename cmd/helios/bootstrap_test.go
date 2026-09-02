package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/config"
)

// TestUsageListsEverySubcommand catches a command added to the switch and not
// to the help text, which is how a feature ships that nobody can find.
func TestUsageListsEverySubcommand(t *testing.T) {
	for _, name := range []string{"serve", "migrate", "bootstrap", "version"} {
		if !strings.Contains(usage, "helios "+name) {
			t.Errorf("usage does not mention %q", name)
		}
	}
}

func TestRunBootstrap_NeedsCredentials(t *testing.T) {
	cfg, err := config.Load(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	err = runBootstrap(context.Background(), cfg, logger, nil)
	if err == nil {
		t.Fatal("bootstrap without an email and password must fail before it touches the database")
	}
	if !strings.Contains(err.Error(), "HELIOS_BOOTSTRAP_EMAIL") {
		t.Errorf("the error must name what to set, got %q", err)
	}
}

func TestRunBootstrap_RejectsUnknownFlags(t *testing.T) {
	cfg, err := config.Load(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	err = runBootstrap(context.Background(), cfg, logger, []string{"--force"})
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("err = %v; an unrecognised flag must not be silently ignored on a command that writes credentials", err)
	}
}
