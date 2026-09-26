package api

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestClientIP(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	cases := []struct {
		name    string
		trusted []netip.Prefix
		remote  string
		xff     string
		want    string
	}{
		{"no proxies configured: the header is ignored", nil, "203.0.113.9:5000", "1.2.3.4", "203.0.113.9"},
		{"an untrusted peer cannot choose its address", proxies, "203.0.113.9:5000", "1.2.3.4", "203.0.113.9"},
		{"a trusted proxy names the client", proxies, "10.0.0.2:5000", "198.51.100.7", "198.51.100.7"},
		{"a forged leftmost entry is skipped", proxies, "10.0.0.2:5000", "1.2.3.4, 198.51.100.7", "198.51.100.7"},
		{"chained proxies are walked past", proxies, "10.0.0.2:5000", "198.51.100.7, 10.0.0.9", "198.51.100.7"},
		{"only proxies in the chain: the outermost one", proxies, "10.0.0.2:5000", "10.0.0.5", "10.0.0.5"},
		{"a trusted proxy with no header is the client", proxies, "10.0.0.2:5000", "", "10.0.0.2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{trustedProxies: tc.trusted}
			r := httptest.NewRequest("POST", "/api/v1/auth/login", nil)
			r.RemoteAddr = tc.remote
			if tc.xff != "" {
				r.Header.Set("X-Forwarded-For", tc.xff)
			}
			if got := s.clientIP(r); got != tc.want {
				t.Errorf("clientIP = %q, want %q", got, tc.want)
			}
		})
	}
}
