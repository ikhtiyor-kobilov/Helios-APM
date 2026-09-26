package config

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// The shipped .env has to load: every value compose passes through is read
// here exactly as the containers read it.
func TestShippedEnvLoads(t *testing.T) {
	f, err := os.Open("../../.env")
	if err != nil {
		t.Skip("no .env beside the module")
	}
	defer f.Close()
	env := map[string]string{}
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok {
			env[k] = v
		}
	}
	cfg, err := Load(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatalf("the shipped .env does not load: %v", err)
	}
	if len(cfg.API.CORSOrigins) != 0 {
		t.Errorf("CORS origins = %v, want none by default", cfg.API.CORSOrigins)
	}
	if cfg.Report.Schedule != "mon 09:00" || cfg.Report.Timezone == "" {
		t.Errorf("report = %+v", cfg.Report)
	}
}
