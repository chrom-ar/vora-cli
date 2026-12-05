package cli

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// An error is reported by its exit code and kind: "error:" lines, one
// JSON object under --json, or nothing once it was reported or on an
// interrupt.
func TestReportError(t *testing.T) {
	interrupted := errors.Join(context.Canceled, errors.New("stopped"))
	tests := []struct {
		name string
		err  error
		json bool
		code int
		want string
	}{
		{"failed", errors.New("boom"), false, ExitError, "error: boom\n"},
		{"failed, json", errors.New("boom"), true, ExitError, `{"error":{"code":"error","message":"boom"}}` + "\n"},
		{"interrupted", interrupted, false, ExitError, ""},
		{"interrupted, json", interrupted, true, ExitError, ""},
		{"reported already", silentError{ExitUsage}, false, ExitUsage, ""},
		{"nothing", nil, false, ExitOK, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			a := &app{env: withDefaults(Env{Stderr: &stderr}), flags: globalFlags{json: tt.json}}
			a.reportError(tt.err)
			if got := stderr.String(); got != tt.want {
				t.Errorf("stderr = %q, want %q", got, tt.want)
			}
			if got := exitCode(tt.err); got != tt.code {
				t.Errorf("exit code = %d, want %d", got, tt.code)
			}
		})
	}
}

// An interrupt's kind is "interrupted"; a usage mistake's is "usage".
func TestClassifyKinds(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		code int
		kind string
	}{
		"interrupted": {context.Canceled, ExitError, "interrupted"},
		"usage":       {usageError{errors.New("x")}, ExitUsage, "usage"},
		"wrapped":     {errors.Join(errors.New("y"), usageError{errors.New("x")}), ExitUsage, "usage"},
		"reported":    {silentError{ExitAuth}, ExitAuth, ""},
	} {
		if code, kind := classify(tc.err); code != tc.code || kind != tc.kind {
			t.Errorf("%s: classify = %d, %q; want %d, %q", name, code, kind, tc.code, tc.kind)
		}
	}
}
