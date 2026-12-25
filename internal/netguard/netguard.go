// Package netguard is the one rule for requests SIRIUS makes to an address
// somebody typed into the console: a synthetic check, a webhook, a chat URL.
//
// Such a request leaves from inside the deployment, so left alone it reaches
// what its author cannot — first of all the cloud metadata service, which hands
// out the machine's own credentials. Private networks are deliberately allowed:
// a self-hosted install watches and notifies internal systems for a living.
package netguard

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"time"
)

// ErrRefused is an address this process does not connect to.
var ErrRefused = errors.New("address refused")

// metadata are the metadata services that do not live in the link-local range.
var metadata = []net.IP{
	net.ParseIP("fd00:ec2::254"),   // AWS, over IPv6
	net.ParseIP("100.100.100.200"), // Alibaba Cloud
}

// CheckIP refuses link-local addresses and the known metadata endpoints.
func CheckIP(ip net.IP) error {
	if ip == nil {
		return nil
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return fmt.Errorf("%w: %s is link-local", ErrRefused, ip)
	}
	for _, known := range metadata {
		if ip.Equal(known) {
			return fmt.Errorf("%w: %s is a cloud metadata service", ErrRefused, ip)
		}
	}
	return nil
}

// Dialer refuses those addresses at the moment of connecting, after DNS: a name
// that resolves to the metadata endpoint is refused the same as the IP, and so
// is one that changed its answer since it was last looked at.
func Dialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{
		Timeout: timeout,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			return CheckIP(net.ParseIP(host))
		},
	}
}

// Client is an HTTP client for a configured destination. A zero timeout leaves
// the bound to the request's context, which is what a long poll needs.
//
// A redirect is followed only when it repeats the same request to the same
// host. Anything else would either drop the body, because a 301 turns a POST
// into a GET, or carry a header holding a secret to a host nobody configured;
// the caller sees the 3xx instead and can say so.
func Client(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = Dialer(10 * time.Second).DialContext
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			first := via[0]
			if len(via) >= 5 || req.Method != first.Method || req.URL.Hostname() != first.URL.Hostname() {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// HideURL takes the address out of an HTTP client's error. Go puts the whole
// URL in there, and for Telegram and Slack the URL is the credential: it would
// end up in the log, in the delivery record and on the console.
func HideURL(err error) error {
	var failed *url.Error
	if errors.As(err, &failed) {
		return failed.Err
	}
	return err
}
