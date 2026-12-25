package netguard

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCheckIPRefusesMetadataAndAllowsPrivateNetworks(t *testing.T) {
	for _, ip := range []string{"169.254.169.254", "::ffff:169.254.169.254", "fe80::1", "fd00:ec2::254", "100.100.100.200"} {
		if err := CheckIP(net.ParseIP(ip)); !errors.Is(err, ErrRefused) {
			t.Errorf("CheckIP(%s) = %v, want ErrRefused", ip, err)
		}
	}
	for _, ip := range []string{"10.0.0.5", "192.168.1.1", "127.0.0.1", "8.8.8.8", "fd00::1"} {
		if err := CheckIP(net.ParseIP(ip)); err != nil {
			t.Errorf("CheckIP(%s) = %v, want it allowed", ip, err)
		}
	}
}

func TestClientRefusesTheMetadataAddress(t *testing.T) {
	transport := Client(2 * time.Second).Transport.(*http.Transport)
	transport.Proxy = nil // the rule is about where this process connects
	_, err := (&http.Client{Transport: transport}).Get("http://169.254.169.254/latest/meta-data/")
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("err = %v, want ErrRefused", err)
	}
}

func TestClientDoesNotCarryASecretToAnotherHost(t *testing.T) {
	reached := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer other.Close()
	// The same listener under another name, so the redirect leaves the host.
	elsewhere := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)
	first := httptest.NewServer(http.RedirectHandler(elsewhere, http.StatusTemporaryRedirect))
	defer first.Close()

	req, _ := http.NewRequest(http.MethodPost, first.URL, strings.NewReader("{}"))
	req.Header.Set("X-Hook-Secret", "s3cret")
	resp, err := Client(2 * time.Second).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if reached || resp.StatusCode != http.StatusTemporaryRedirect {
		t.Errorf("reached=%v status=%d, want the redirect handed back unfollowed", reached, resp.StatusCode)
	}
}

func TestClientFollowsAMethodPreservingRedirectOnTheSameHost(t *testing.T) {
	var got string
	mux := http.NewServeMux()
	mux.Handle("/old", http.RedirectHandler("/new", http.StatusPermanentRedirect))
	mux.HandleFunc("/new", func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = r.Method + " " + string(body)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	resp, err := Client(2*time.Second).Post(server.URL+"/old", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if got != "POST {}" {
		t.Errorf("the final address received %q, want the same POST", got)
	}
}

func TestHideURLKeepsTheReasonAndDropsTheAddress(t *testing.T) {
	_, err := Client(time.Second).Get("http://127.0.0.1:1/bot123:SECRET/getMe")
	if err == nil || !strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("precondition: err = %v", err)
	}
	if hidden := HideURL(err).Error(); strings.Contains(hidden, "SECRET") || !strings.Contains(hidden, "refused") {
		t.Errorf("HideURL = %q", hidden)
	}
}
