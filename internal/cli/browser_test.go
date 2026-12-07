package cli

import "testing"

// Only an http(s) URL is handed to the opener: URLs come from the server.
func TestOpenBrowserRefusesWhatIsNotHTTP(t *testing.T) {
	for _, raw := range []string{"file:///etc/passwd", "-a App", "https://", "nope"} {
		if err := OpenBrowser(raw); err == nil {
			t.Errorf("OpenBrowser(%q) succeeded", raw)
		}
	}
}
