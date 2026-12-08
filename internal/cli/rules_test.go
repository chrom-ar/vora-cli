package cli

import "testing"

func TestParseAnchor(t *testing.T) {
	for in, want := range map[string]struct {
		path       string
		start, end int
	}{
		"src/app.ts:12-14": {"src/app.ts", 12, 14},
		"src/app.ts:12":    {"src/app.ts", 12, 12},
		"C:/x.ts:3":        {"C:/x.ts", 3, 3},
	} {
		path, start, end, err := parseAnchor(in)
		if err != nil || path != want.path || start != want.start || end != want.end {
			t.Errorf("parseAnchor(%q) = %q, %d, %d, %v", in, path, start, end, err)
		}
	}
	for _, in := range []string{"src/app.ts", "src/app.ts:14-12", "src/app.ts:0", ":3", "src/app.ts:x", "src/app.ts:3-"} {
		if _, _, _, err := parseAnchor(in); err == nil {
			t.Errorf("parseAnchor(%q) took it", in)
		}
	}
}
