// Package testguard blocks non-loopback network calls made from tests.
//
// Test packages blank-import this package (directly or through
// internal/testguard/offline) so its init runs once for each test binary.
// Production code never imports it, so the guard stays out of the
// shipped build.
package testguard

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
)

// init wraps the default HTTP transport's dialer. Every account client in
// Star uses a nil Transport (the default), so a test that reaches for a
// real backend through DECA_API_KEY or a saved session fails loudly here
// instead of touching that backend.
func init() {
	// Provider catalog refreshes are background network calls unrelated
	// to a test's assertions. Keep them offline in every test binary;
	// tests that exercise the refresh path inject their own fake clients.
	_ = os.Setenv("CRUSH_DISABLE_PROVIDER_AUTO_UPDATE", "1")

	tr, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return
	}
	dial := tr.DialContext
	if dial == nil {
		d := &net.Dialer{}
		dial = d.DialContext
	}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			host = addr
		}
		if !isLoopbackHost(host) {
			msg := fmt.Sprintf(
				"testguard: blocked non-loopback network call to %q (network %q) during go test; use a local fake server instead of a real account credential",
				addr, network,
			)
			fmt.Fprintln(os.Stderr, msg)
			panic(msg)
		}
		return dial(ctx, network, addr)
	}
}

// isLoopbackHost reports whether host is a loopback literal or localhost.
// It deliberately avoids DNS so a non-local hostname is blocked before
// any lookup can leave the machine.
func isLoopbackHost(host string) bool {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
