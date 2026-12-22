package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/auth"
	"github.com/chrom-ar/vora-cli/internal/channel"
	"github.com/chrom-ar/vora-cli/internal/follow"
	"github.com/chrom-ar/vora-cli/internal/target"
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

// Vora's answers map to exit codes and JSON codes.
func TestClassifyAPIErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		code int
		kind string
	}{
		"not signed in":     {notSignedIn{url: "https://vora.test"}, ExitAuth, "unauthorized"},
		"401":               {&api.Error{Status: http.StatusUnauthorized, Code: "unauthorized", Message: "Sign in with a personal token."}, ExitAuth, "unauthorized"},
		"read-only":         {&api.Error{Status: http.StatusForbidden, Code: "read_only", Message: "This token is read-only."}, ExitAuth, "read_only"},
		"forbidden":         {&api.Error{Status: http.StatusForbidden, Code: "forbidden", Message: "Your role doesn't allow that."}, ExitError, "forbidden"},
		"not found":         {&api.Error{Status: http.StatusNotFound, Code: "not_found", Message: "That doesn't exist, or you can't see it."}, ExitError, "not_found"},
		"invalid parameter": {&api.Error{Status: http.StatusBadRequest, Code: "invalid", Message: "limit must be a number from 1 to 100."}, ExitUsage, "invalid"},
		"validation":        {&api.Error{Status: http.StatusUnprocessableEntity, Code: "invalid", Message: "Some values aren't valid."}, ExitError, "invalid"},
		"not the envelope":  {&api.Error{Status: http.StatusBadGateway, Code: "http_error", Message: "HTTP 502 Bad Gateway"}, ExitError, "http_error"},
		"no code":           {&api.Error{Status: http.StatusBadGateway, Message: "x"}, ExitError, "error"},
		"denied":            {auth.ErrDenied, ExitAuth, "access_denied"},
		"expired":           {auth.ErrExpired, ExitAuth, "expired_token"},
	} {
		if code, kind := classify(tc.err); code != tc.code || kind != tc.kind {
			t.Errorf("%s: classify = %d, %q; want %d, %q", name, code, kind, tc.code, tc.kind)
		}
	}
}

// noAPI is a Vora nothing is asked: the resolver's answers all come
// from what was named.
type noAPI struct{}

func (noAPI) Me(context.Context) (*api.Me, []byte, error) { return nil, nil, errors.New("asked Vora") }

func (noAPI) Workspaces(context.Context, string) ([]api.Workspace, []byte, error) {
	return nil, nil, errors.New("asked Vora")
}

// The hints say what to do next, and only what can help.
func TestHints(t *testing.T) {
	chooser := &target.Resolver{API: noAPI{}, Default: target.Default{Org: "gone"}}
	if _, err := chooser.Org(context.Background()); err != nil {
		t.Fatal(err)
	}
	unauthorized := &api.Error{Status: http.StatusUnauthorized, Code: "unauthorized"}
	notFound := &api.Error{Status: http.StatusNotFound, Code: "not_found"}
	for name, tc := range map[string]struct {
		app  *app
		err  error
		want string
	}{
		"not signed in":               {&app{}, notSignedIn{url: "https://vora.test"}, "run: vora login (or set VORA_TOKEN)"},
		"401":                         {&app{}, unauthorized, "run: vora login"},
		"401 with VORA_TOKEN":         {&app{session: &session{fromEnv: true}}, unauthorized, "this VORA_TOKEN was refused: check it, or unset it and run: vora login"},
		"read-only":                   {&app{}, &api.Error{Status: http.StatusForbidden, Code: "read_only"}, "this token is read-only; create one with write access, or run: vora login"},
		"not found":                   {&app{}, notFound, ""},
		"not found, a default in use": {&app{chooser: chooser}, notFound, "gone is the default set with vora use; if this token can't see it: vora use <org>"},
		"not found, naming a finding": {&app{chooser: chooser, namesOne: true}, notFound, ""},
	} {
		if got := tc.app.hint(tc.err); got != tc.want {
			t.Errorf("%s: hint = %q, want %q", name, got, tc.want)
		}
	}
}

// A report has Vora's message, its fields, the hint and, under --json,
// its url; never a raw control character.
func TestReportAPIError(t *testing.T) {
	err := &api.Error{
		Status: http.StatusUnprocessableEntity, Code: "invalid", Message: "Fix these.\x1b[2J",
		Fields: map[string][]string{"ref": {"isn't a branch"}},
	}
	var stderr bytes.Buffer
	a := &app{env: withDefaults(Env{Stderr: &stderr})}
	a.reportError(err)
	if want := "error: Fix these.�[2J\n  ref: isn't a branch\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
	stderr.Reset()
	a.flags.json = true
	a.reportError(err)
	if want := `{"error":{"code":"invalid","fields":{"ref":["isn't a branch"]},"message":"Fix these.�[2J"}}` + "\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
	stderr.Reset()
	a.reportError(&api.Error{Status: http.StatusForbidden, Code: "signature_required", Message: "Sign to dismiss.", URL: "https://vora.test/findings/x"})
	if want := `{"error":{"code":"signature_required","message":"Sign to dismiss.","url":"https://vora.test/findings/x"}}` + "\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}

// Several to choose from and a malformed slug are usage mistakes; having
// none is a plain failure.
func TestClassifyTargetErrors(t *testing.T) {
	ambiguous := &target.ChoiceError{Message: "you're in 2 organizations; pass --org acme (or globex)", Kind: target.ErrAmbiguous}
	none := &target.ChoiceError{Message: "you're in no organizations", Kind: target.ErrNone}
	for name, tc := range map[string]struct {
		err  error
		code int
		kind string
	}{
		"several":  {ambiguous, ExitUsage, "usage"},
		"bad slug": {&target.BadSlugError{Slug: "a/b"}, ExitUsage, "usage"},
		"none":     {none, ExitError, "error"},
	} {
		if code, kind := classify(tc.err); code != tc.code || kind != tc.kind {
			t.Errorf("%s: classify = %d, %q; want %d, %q", name, code, kind, tc.code, tc.kind)
		}
	}
	var stderr bytes.Buffer
	(&app{env: withDefaults(Env{Stderr: &stderr})}).reportError(ambiguous)
	if want := "error: you're in 2 organizations; pass --org acme (or globex)\nRun vora --help for usage.\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}

// What Vora leaves for vora to say: the scan already running, where to
// sign, and whom to ask.
func TestHintsForScansAndFindings(t *testing.T) {
	for name, tc := range map[string]struct {
		app  *app
		err  error
		want string
	}{
		"already running": {&app{}, &api.Error{Status: http.StatusConflict, Code: "scan_in_progress", Message: "A scan of that commit is already queued or running.", ScanID: "71992ec0-b1e4-4569-b4c9-b2946c3b31b1"}, "it's already running: vora scans show 71992ec0-b1e4-4569-b4c9-b2946c3b31b1"},
		"where to sign":   {&app{}, &api.Error{Status: http.StatusForbidden, Code: "signature_required", Message: "Your organization requires a signature for this change. Make it in the web app.", URL: "https://vora.test/findings/x"}, "only you can sign it, in the browser: https://vora.test/findings/x"},
		"not allowed":     {&app{tenant: &target.Tenant{Org: "acme"}, forbidden: "start scans"}, &api.Error{Status: http.StatusForbidden, Code: "forbidden", Message: "Your role doesn't allow that."}, "ask an admin of acme to let you start scans"},
		"a hostile id":    {&app{}, &api.Error{Status: http.StatusConflict, Code: "scan_in_progress", ScanID: "x\x1b[2J"}, "it's already running: vora scans show x�[2J"},
		"a hostile org":   {&app{tenant: &target.Tenant{Org: "a\x1bb"}, forbidden: "read findings"}, &api.Error{Status: http.StatusForbidden, Code: "forbidden"}, "ask an admin of a�b to let you read findings"},
		"protected":       {&app{}, &api.Error{Status: http.StatusForbidden, Code: "protected_finding", Message: "An agent can't dismiss or accept this finding. A person must."}, "only a person can change this finding: run vora login without --agent"},
	} {
		if got := tc.app.hint(tc.err); got != tc.want {
			t.Errorf("%s: hint = %q, want %q", name, got, tc.want)
		}
	}
}

// Under --json, the running scan's id is in the error, for agents.
func TestJSONErrorNamesTheRunningScan(t *testing.T) {
	var stderr bytes.Buffer
	a := &app{env: withDefaults(Env{Stderr: &stderr}), flags: globalFlags{json: true}}
	a.reportError(&api.Error{Status: http.StatusConflict, Code: "scan_in_progress", Message: "Already running.", ScanID: "71992ec0-b1e4-4569-b4c9-b2946c3b31b1"})
	if want := `{"error":{"code":"scan_in_progress","message":"Already running.","scan_id":"71992ec0-b1e4-4569-b4c9-b2946c3b31b1"}}` + "\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}

// A scan that failed, or --fail-on matching, exits 4: a JSON line under
// --json; otherwise the fail-on message alone, and nothing for a failed
// scan, whose summary already said it.
func TestScanErrorExits4(t *testing.T) {
	failOn := scanError{code: "fail_on", message: "2 findings at or above high: 3f1c9a52, bf080ece"}
	failed := scanError{code: "scan_failed", message: "The clone timed out.", told: true}
	for _, e := range []scanError{failOn, failed} {
		if code, kind := classify(e); code != ExitScan || kind != e.code {
			t.Errorf("classify(%s) = %d, %q", e.code, code, kind)
		}
	}
	for _, tc := range []struct {
		err  scanError
		json bool
		want string
	}{
		{failOn, true, `{"error":{"code":"fail_on","message":"2 findings at or above high: 3f1c9a52, bf080ece"}}` + "\n"},
		{failed, true, `{"error":{"code":"scan_failed","message":"The clone timed out."}}` + "\n"},
		{failOn, false, "2 findings at or above high: 3f1c9a52, bf080ece\n"},
		{failed, false, ""},
	} {
		var stderr bytes.Buffer
		a := &app{env: withDefaults(Env{Stderr: &stderr}), flags: globalFlags{json: tc.json}}
		a.reportError(tc.err)
		if stderr.String() != tc.want {
			t.Errorf("%s, json %v: stderr = %q, want %q", tc.err.code, tc.json, stderr.String(), tc.want)
		}
	}
}

// A token revoked while following exits 3, saying to sign in again.
func TestRevokedWhileFollowing(t *testing.T) {
	lost := &follow.AccessLostError{Code: "unauthorized"}
	if code, kind := classify(lost); code != ExitAuth || kind != "unauthorized" {
		t.Errorf("classify = %d, %q", code, kind)
	}
	if got := (&app{}).hint(lost); got != "run: vora login" {
		t.Errorf("hint = %q", got)
	}
	if code, _ := classify(&follow.AccessLostError{Code: "not_found"}); code != ExitError {
		t.Errorf("not_found: exit %d", code)
	}
	if code, _ := classify(&channel.JoinError{Code: "forbidden"}); code != ExitError {
		t.Errorf("a refused join: exit %d", code)
	}
}

// Vora's stream saying the token expired is enough, even when /me can't be
// asked.
func TestStreamTokenExpired(t *testing.T) {
	for name, err := range map[string]error{
		"join":        fmt.Errorf("following: %w", &channel.JoinError{Code: "token_expired", Message: "This token has expired."}),
		"access_lost": &follow.AccessLostError{Code: "token_expired"},
	} {
		a := &app{session: &session{fromEnv: true}}
		got := a.whyRevoked(t.Context(), err)
		if code, kind := classify(got); code != ExitAuth || kind != "token_expired" {
			t.Errorf("%s: classify = %d, %q", name, code, kind)
		}
		if got := a.hint(got); !strings.Contains(got, "has expired") {
			t.Errorf("%s: hint = %q", name, got)
		}
	}
}

// A revoked VORA_TOKEN can't be helped by vora login.
func TestRevokedEnvTokenHint(t *testing.T) {
	a := &app{session: &session{fromEnv: true}}
	if got := a.hint(&follow.AccessLostError{Code: "unauthorized"}); got != "this VORA_TOKEN was refused: check it, or unset it and run: vora login" {
		t.Errorf("hint = %q", got)
	}
}

// Lost access says why in its JSON code, and whom to ask.
func TestAccessLostCodes(t *testing.T) {
	for _, code := range []string{"forbidden", "not_found"} {
		if got, kind := classify(&follow.AccessLostError{Code: code}); got != ExitError || kind != code {
			t.Errorf("%s: classify = %d, %q", code, got, kind)
		}
	}
	a := &app{tenant: &target.Tenant{Org: "acme"}, forbidden: "read findings"}
	if got := a.hint(&follow.AccessLostError{Code: "forbidden"}); got != "ask an admin of acme to let you read findings" {
		t.Errorf("hint = %q", got)
	}
}

// An ambiguous prefix's matches are Vora's text: made safe in both forms.
func TestAmbiguousMatchesAreMadeSafe(t *testing.T) {
	err := &api.Error{Status: http.StatusConflict, Code: "ambiguous", Message: "Give more of it.", Matches: []string{"a1b2c3d4\x1b[2J"}}
	for json, want := range map[bool]string{
		false: "error: Give more of it.\n  a1b2c3d4�[2J\n",
		true:  `{"error":{"code":"ambiguous","matches":["a1b2c3d4` + "�" + `[2J"],"message":"Give more of it."}}` + "\n",
	} {
		var stderr bytes.Buffer
		a := &app{env: withDefaults(Env{Stderr: &stderr}), flags: globalFlags{json: json}}
		a.reportError(err)
		if stderr.String() != want {
			t.Errorf("json=%v: stderr = %q, want %q", json, stderr.String(), want)
		}
	}
}

// A verdict that isn't a pass exits 1 with the verdict as its code;
// when the answer was already printed, text mode adds nothing.
func TestVerdictErrorExits1(t *testing.T) {
	told := verdictError{code: "scanning", message: "fix/shell is being scanned (0f81d935).", told: true}
	if code, kind := classify(told); code != ExitError || kind != "scanning" {
		t.Errorf("classify = %d, %q", code, kind)
	}
	for _, tc := range []struct {
		err  verdictError
		json bool
		want string
	}{
		{told, false, ""},
		{verdictError{code: "timeout", message: "fix/shell still not scanned after 30m0s"}, false, "error: fix/shell still not scanned after 30m0s\n"},
		{told, true, `{"error":{"code":"scanning","message":"fix/shell is being scanned (0f81d935)."}}` + "\n"},
	} {
		var stderr bytes.Buffer
		a := &app{env: withDefaults(Env{Stderr: &stderr}), flags: globalFlags{json: tc.json}}
		a.reportError(tc.err)
		if stderr.String() != tc.want {
			t.Errorf("%+v: stderr = %q, want %q", tc.err, stderr.String(), tc.want)
		}
	}
}

// Vora refusing a command's arguments is a usage exit, with its fields
// and without the help line.
func TestArgsErrorExits2(t *testing.T) {
	err := argsError{&api.Error{Status: http.StatusUnprocessableEntity, Code: "invalid", Message: "Some values aren't valid.", Fields: map[string][]string{"ref": {"is the default branch"}}}}
	if code, kind := classify(err); code != ExitUsage || kind != "invalid" {
		t.Errorf("classify = %d, %q", code, kind)
	}
	var stderr bytes.Buffer
	a := &app{env: withDefaults(Env{Stderr: &stderr})}
	a.reportError(err)
	if want := "error: Some values aren't valid.\n  ref: is the default branch\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}

// A finding still there exits 4; its line is already on stdout.
func TestPresentIsQuietWhenTold(t *testing.T) {
	err := scanError{code: "present", message: "3f1c9a52 is still there on fix/shell.", told: true}
	if code, kind := classify(err); code != ExitScan || kind != "present" {
		t.Errorf("classify = %d, %q", code, kind)
	}
	var stderr bytes.Buffer
	a := &app{env: withDefaults(Env{Stderr: &stderr})}
	a.reportError(err)
	if stderr.String() != "" {
		t.Errorf("stderr = %q", stderr.String())
	}
}

// Field names without messages read as empty lists under --json.
func TestFieldNamesAreEmptyListsInJSON(t *testing.T) {
	var stderr bytes.Buffer
	a := &app{env: withDefaults(Env{Stderr: &stderr}), flags: globalFlags{json: true}}
	a.reportError(&api.Error{Status: 422, Code: "invalid", Message: "No.", Fields: map[string][]string{"ref": {}}})
	if want := `{"error":{"code":"invalid","fields":{"ref":[]},"message":"No."}}` + "\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}
