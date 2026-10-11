package migrate

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// A migration applied from a Linux image and read again from a Windows
// checkout differs only in its line endings. It is the same migration.
func TestChecksum_IgnoresLineEndings(t *testing.T) {
	lf := Migration{Version: 1, Statements: []string{"CREATE TABLE t (\n  id INT\n)"}}
	crlf := Migration{Version: 1, Statements: []string{"CREATE TABLE t (\r\n  id INT\r\n)"}}
	if lf.Checksum() != crlf.Checksum() {
		t.Error("a CRLF checkout reads as an edited migration")
	}
	edited := Migration{Version: 1, Statements: []string{"CREATE TABLE t (\n  id BIGINT\n)"}}
	if lf.Checksum() == edited.Checksum() {
		t.Error("a real edit is no longer detected")
	}
}

// An instance migrated from a CRLF checkout before the normalisation recorded
// the raw checksum. The same file is still the same migration.
func TestMatches_AcceptsTheChecksumRecordedBeforeNormalisation(t *testing.T) {
	crlf := Migration{Version: 1, Statements: []string{"CREATE TABLE t (\r\n  id INT\r\n)"}}
	legacy := Migration{Version: 1, Statements: []string{"CREATE TABLE t (\r\n  id INT\r\n)"}}
	raw := legacyChecksum(legacy)
	if !crlf.Matches(raw) || !crlf.Matches(crlf.Checksum()) {
		t.Error("a recorded checksum of the same file was refused")
	}
	if crlf.Matches("0000") {
		t.Error("a foreign checksum was accepted")
	}
}

func legacyChecksum(m Migration) string {
	h := sha256.New()
	for _, s := range m.Statements {
		h.Write([]byte(strings.TrimSpace(s)))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
