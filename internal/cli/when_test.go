package cli

import (
	"testing"
	"time"
)

func TestWhenFlag(t *testing.T) {
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.FixedZone("UTC-3", -3*3600))
	for in, want := range map[string]string{
		"":                                 "",
		"7d":                               "2026-12-01T13:00:00Z",
		"24h":                              "2026-12-07T13:00:00Z",
		"2026-12-01":                       "2026-12-01T00:00:00Z",
		"2026-12-01T09:00:00-03:00":        "2026-12-01T12:00:00Z",
		"2026-12-01T09:00:00.123456-03:00": "2026-12-01T12:00:00.123456Z",
	} {
		if got, err := whenFlag("since", in, now); err != nil || got != want {
			t.Errorf("whenFlag(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"soon", "-3d", "7x", "-24h", "0d", "300000d"} {
		_, err := whenFlag("since", in, now)
		if code, _ := classify(err); code != ExitUsage {
			t.Errorf("whenFlag(%q) = %v, exit %d", in, err, code)
		}
	}
}
