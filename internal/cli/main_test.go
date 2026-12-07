package cli

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
)

// TestMain keeps the package's tests off the network: a test that builds
// an Env without its own server's --url would otherwise reach the real
// Vora, which the default URL names.
func TestMain(m *testing.M) {
	http.DefaultTransport = loopbackOnly{http.DefaultTransport}
	os.Exit(m.Run())
}

// loopbackOnly passes requests to loopback addresses on, and fails
// every other before it is dialed.
type loopbackOnly struct{ http.RoundTripper }

func (l loopbackOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if ip := net.ParseIP(r.URL.Hostname()); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("blocked: a test asked for %s; tests talk only to their own servers", r.URL.Host)
	}
	return l.RoundTripper.RoundTrip(r)
}

// The guard itself: the real Vora's address is refused without a request.
func TestTestsDontReachTheRealVora(t *testing.T) {
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://app.vora.chrom.ar/api/v1/ping", nil)
	resp, err := http.DefaultClient.Do(req)
	if err == nil || !strings.Contains(err.Error(), "blocked: a test asked for") {
		if resp != nil {
			_ = resp.Body.Close()
		}
		t.Fatalf("err = %v, want the guard's", err)
	}
}
