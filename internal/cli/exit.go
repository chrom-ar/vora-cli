package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/auth"
	"github.com/chrom-ar/vora-cli/internal/channel"
	"github.com/chrom-ar/vora-cli/internal/follow"
	"github.com/chrom-ar/vora-cli/internal/render"
	"github.com/chrom-ar/vora-cli/internal/target"
)

// Exit codes. They are a public contract: scripts and agents branch
// on them.
const (
	ExitOK    = 0 // Done.
	ExitError = 1 // Vora refused or failed: not found, not allowed, validation, network, server error.
	ExitUsage = 2 // Wrong usage (unknown flag, missing argument).
	ExitAuth  = 3 // Not signed in, a rejected or revoked token, or a read-only token asked to change something.
	ExitScan  = 4 // scans follow: the scan failed, or --fail-on can't pass; findings fixed: still there.
)

// scanError is exit 4: a followed scan failed (scan_failed), --fail-on
// can't pass (fail_on, broken_conditions, not_reviewed, needs_approval), or
// a finding is still there (present). told: the
// answer is already on stdout, so text mode says nothing more.
type scanError struct {
	code, message string
	told          bool
}

func (e scanError) Error() string { return e.message }

// usageError marks an error caused by how the command was invoked.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// verdictError is exit 1 with the verdict as its code: a check that
// isn't a pass yet (scanning, not_scanned, failed, in_progress, timeout,
// …). told as in scanError.
type verdictError struct {
	code, message string
	told          bool
}

func (e verdictError) Error() string { return e.message }

// notFoundError is a name the CLI looked up and didn't find: exit 1,
// code not_found, as Vora's own 404s.
type notFoundError struct{ error }

func (e notFoundError) Unwrap() error { return e.error }

// argsError is Vora refusing the command's arguments: a usage exit,
// with Vora's message and fields.
type argsError struct{ err error }

func (e argsError) Error() string { return e.err.Error() }
func (e argsError) Unwrap() error { return e.err }

// silentError has been reported already; it only carries the exit code.
type silentError struct{ code int }

func (e silentError) Error() string { return fmt.Sprintf("exit %d", e.code) }

func classify(err error) (int, string) {
	var (
		ue     usageError
		se     silentError
		ns     notSignedIn
		sc     scanError
		ve     verdictError
		ae     argsError
		lost   *follow.AccessLostError
		nf     notFoundError
		apiErr *api.Error
	)
	switch {
	case err == nil:
		return ExitOK, ""
	case errors.As(err, &se):
		return se.code, ""
	case errors.As(err, &sc):
		return ExitScan, sc.code
	case errors.As(err, &ve):
		return ExitError, ve.code
	case errors.As(err, &nf):
		return ExitError, "not_found"
	case errors.As(err, &ae):
		return ExitUsage, "invalid"
	case errors.Is(err, channel.ErrRevoked):
		return ExitAuth, "unauthorized"
	case errors.As(err, &lost):
		return ExitError, cmp.Or(lost.Code, "error")
	case errors.As(err, &ue), errors.Is(err, target.ErrAmbiguous), errors.Is(err, target.ErrBadSlug):
		return ExitUsage, "usage"
	case errors.As(err, &ns):
		return ExitAuth, "unauthorized"
	case errors.Is(err, auth.ErrDenied):
		return ExitAuth, "access_denied"
	case errors.Is(err, auth.ErrExpired):
		return ExitAuth, "expired_token"
	case errors.As(err, &apiErr):
		switch {
		case apiErr.Status == http.StatusUnauthorized, apiErr.Code == "read_only":
			return ExitAuth, cmp.Or(apiErr.Code, "unauthorized")
		case apiErr.Status == http.StatusBadRequest, apiErr.Code == "ambiguous":
			return ExitUsage, cmp.Or(apiErr.Code, "invalid")
		}
		return ExitError, cmp.Or(apiErr.Code, "error")
	case errors.Is(err, context.Canceled):
		return ExitError, "interrupted"
	}
	return ExitError, "error"
}

func exitCode(err error) int {
	code, _ := classify(err)
	return code
}

// hint is what to do next, when there's something to say.
func (a *app) hint(err error) string {
	var ns notSignedIn
	switch {
	case errors.As(err, &ns):
		return "run: vora login (or set VORA_TOKEN)"
	case errors.Is(err, api.ErrTokenExpired) && a.session != nil && a.session.fromEnv:
		return "this VORA_TOKEN has expired: make a new one, or unset it and run: vora login"
	case errors.Is(err, api.ErrUnauthorized), errors.Is(err, channel.ErrRevoked):
		if a.session != nil && a.session.fromEnv {
			return "this VORA_TOKEN was refused: check it, or unset it and run: vora login"
		}
		return "run: vora login"
	case errors.Is(err, api.ErrNotFound) && a.chooser != nil && !a.namesOne:
		if org, fromDefault := a.chooser.Resolved(); fromDefault {
			return org + " is the default set with vora use; if this token can't see it: vora use <org>"
		}
	case apiErrWith(err, "too_many_findings") && apiErrOf(err).Limit > 0:
		return tooMany(apiErrOf(err))
	case errors.Is(err, api.ErrReadOnly):
		return "this token is read-only; create one with write access, or run: vora login"
	case apiErrWith(err, "scan_in_progress") && apiErrOf(err).ScanID != "":
		return "it's already running: vora scans show " + render.Safe(apiErrOf(err).ScanID)
	case apiErrWith(err, "signature_required") && apiErrOf(err).URL != "":
		return "only you can sign it, in the browser: " + render.Safe(apiErrOf(err).URL)
	case apiErrWith(err, "protected_finding"):
		return "only a person can change this finding: run vora login without --agent"
	case errCode(err) == "forbidden" && a.forbidden != "" && a.tenant != nil:
		return "ask an admin of " + render.Safe(a.tenant.Org) + " to let you " + a.forbidden
	}
	return ""
}

// reportError writes err to stderr: "error:" lines, or one JSON object
// under --json.
func (a *app) reportError(err error) {
	code, kind := classify(err)
	if kind == "" || errors.Is(err, context.Canceled) {
		return
	}
	var apiErr *api.Error
	fields := map[string][]string{}
	if errors.As(err, &apiErr) {
		fields = apiErr.Fields
	}
	msg := render.Safe(err.Error())
	w := a.env.Stderr
	if a.flags.json {
		e := map[string]any{"code": kind, "message": msg}
		if len(fields) > 0 {
			e["fields"] = fields
		}
		if apiErr != nil && apiErr.URL != "" {
			e["url"] = render.Safe(apiErr.URL)
		}
		if apiErr != nil && apiErr.ScanID != "" {
			e["scan_id"] = render.Safe(apiErr.ScanID)
		}
		if apiErr != nil && apiErr.Limit > 0 {
			e["count"], e["limit"] = apiErr.Count, apiErr.Limit
		}
		if apiErr != nil && len(apiErr.Matches) > 0 {
			e["matches"] = safeAll(apiErr.Matches)
		}
		b, _ := json.Marshal(map[string]any{"error": e})
		fmt.Fprintf(w, "%s\n", b)
		return
	}
	var sc scanError
	var ve verdictError
	switch {
	case errors.As(err, &sc) && sc.told, errors.As(err, &ve) && ve.told:
		return
	case code == ExitScan:
		fmt.Fprintln(w, msg)
		return
	}
	fmt.Fprintf(w, "error: %s\n", msg)
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if len(fields[name]) == 0 {
			fmt.Fprintf(w, "  %s\n", render.Safe(name))
			continue
		}
		fmt.Fprintf(w, "  %s: %s\n", render.Safe(name), render.Safe(strings.Join(fields[name], ", ")))
	}
	if apiErr != nil {
		for _, id := range safeAll(apiErr.Matches) {
			fmt.Fprintf(w, "  %s\n", id)
		}
	}
	if h := a.hint(err); h != "" {
		fmt.Fprintln(w, h)
	}
	var ue usageError
	if code == ExitUsage && (errors.As(err, &ue) || errors.Is(err, target.ErrAmbiguous) || errors.Is(err, target.ErrBadSlug)) {
		fmt.Fprintln(w, "Run vora --help for usage.")
	}
}

func apiErrOf(err error) *api.Error {
	var e *api.Error
	errors.As(err, &e)
	return e
}

func apiErrWith(err error, code string) bool {
	e := apiErrOf(err)
	return e != nil && e.Code == code
}

// errCode is the code Vora gave an error, over REST or on the stream.
func errCode(err error) string {
	var lost *follow.AccessLostError
	if errors.As(err, &lost) {
		return lost.Code
	}
	var join *channel.JoinError
	if errors.As(err, &join) {
		return join.Code
	}
	if e := apiErrOf(err); e != nil {
		return e.Code
	}
	return ""
}

// safeAll is Vora's strings, each made safe.
func safeAll(ss []string) []string {
	safe := make([]string, len(ss))
	for i, s := range ss {
		safe[i] = render.Safe(s)
	}
	return safe
}

// whyRevoked is err, or a token_expired when err is the live stream
// closing because the token ended: in the words of /me, which an older
// Vora's bare "unauthorized" needs, else in vora's own.
func (a *app) whyRevoked(ctx context.Context, err error) error {
	if !errors.Is(err, channel.ErrRevoked) {
		return err
	}
	if meErr := a.askMe(ctx); errors.Is(meErr, api.ErrTokenExpired) {
		return meErr
	}
	if errCode(err) == "token_expired" {
		return &api.Error{Status: http.StatusUnauthorized, Code: "token_expired", Message: "the token has expired"}
	}
	return err
}

// askMe is what Vora answers to the session's token, nil when it takes it
// or there is none to try.
func (a *app) askMe(ctx context.Context) error {
	if a.session == nil || a.session.token == "" {
		return nil
	}
	c, err := a.newClient(a.session.url, a.session.token, a.session.lang)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
	defer cancel()
	_, _, err = c.Me(ctx)
	return err
}
