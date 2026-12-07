// Package target chooses the organization and workspace a command works
// on: --org and --workspace, VORA_ORG and VORA_WORKSPACE, the default
// from vora use, or the only one there is. When it's ambiguous, the
// error lists the choices.
package target

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/auth"
)

// Errors to test for with errors.Is: ErrAmbiguous when several could be
// meant, ErrNone when there is no organization or no workspace.
var (
	ErrAmbiguous = errors.New("say which")
	ErrNone      = errors.New("there is none")
	ErrBadSlug   = errors.New("not a slug")
)

// ChoiceError says why there is no single answer. It matches Kind.
type ChoiceError struct {
	Message string
	Kind    error
}

func (e *ChoiceError) Error() string { return e.Message }

// Is matches the error's kind.
func (e *ChoiceError) Is(target error) bool { return target == e.Kind }

// BadSlugError is a flag holding something that can't be a slug.
type BadSlugError struct {
	Slug string
}

func (e *BadSlugError) Error() string { return fmt.Sprintf("%q isn't a slug", e.Slug) }

// Is matches ErrBadSlug.
func (e *BadSlugError) Is(target error) bool { return target == ErrBadSlug }

// API is what choosing needs from Vora.
type API interface {
	Me(ctx context.Context) (*api.Me, []byte, error)
	Workspaces(ctx context.Context, org string) ([]api.Workspace, []byte, error)
}

// Default is what vora use stored for this Vora.
type Default = auth.Default

// Tenant is an organization and one of its workspaces, by slug.
type Tenant struct {
	Org, Workspace string
}

// Resolver chooses, asking Vora only when nothing named them, and only
// once.
type Resolver struct {
	API                    API
	FlagOrg, FlagWorkspace string // --org, --workspace
	EnvOrg, EnvWorkspace   string // VORA_ORG, VORA_WORKSPACE
	Default                Default

	org, workspace string // What it resolved so far.
	orgDefault     bool   // The organization came from Default, not from a flag.
}

// Org is the organization's slug.
func (r *Resolver) Org(ctx context.Context) (string, error) {
	if r.org != "" {
		return r.org, nil
	}
	if given := first(r.FlagOrg, r.EnvOrg, r.Default.Org); given != "" {
		if !isSlug(given) {
			return "", &BadSlugError{Slug: given}
		}
		r.org, r.orgDefault = given, first(r.FlagOrg, r.EnvOrg) == ""
		return r.org, nil
	}
	me, _, err := r.API.Me(ctx)
	if err != nil {
		return "", err
	}
	slugs := make([]string, 0, len(me.Organizations))
	for _, o := range me.Organizations {
		slugs = append(slugs, o.Slug)
	}
	if r.org, err = sole(slugs, func(n int) string {
		if n == 0 {
			return "you're in no organizations"
		}
		return fmt.Sprintf("you're in %d organizations", n)
	}, "--org"); err != nil {
		return "", err
	}
	return r.org, nil
}

// Resolved is the organization chosen so far, and whether it came from
// the default rather than being named.
func (r *Resolver) Resolved() (org string, fromDefault bool) {
	return r.org, r.orgDefault
}

// Tenant is the organization and, in it, the workspace.
func (r *Resolver) Tenant(ctx context.Context) (Tenant, error) {
	org, err := r.Org(ctx)
	if err != nil {
		return Tenant{}, err
	}
	if r.workspace == "" {
		if r.workspace, err = r.workspaceOf(ctx, org); err != nil {
			return Tenant{}, err
		}
	}
	return Tenant{Org: org, Workspace: r.workspace}, nil
}

func (r *Resolver) workspaceOf(ctx context.Context, org string) (string, error) {
	def := ""
	if r.Default.Org == org {
		def = r.Default.Workspace
	}
	if given := first(r.FlagWorkspace, r.EnvWorkspace, def); given != "" {
		if !isSlug(given) {
			return "", &BadSlugError{Slug: given}
		}
		return given, nil
	}
	ws, _, err := r.API.Workspaces(ctx, org)
	if err != nil {
		return "", err
	}
	slugs := make([]string, 0, len(ws))
	for _, w := range ws {
		slugs = append(slugs, w.Slug)
	}
	return sole(slugs, func(n int) string {
		if n == 0 {
			return org + " has no workspace you're a member of"
		}
		return fmt.Sprintf("%s has %d workspaces", org, n)
	}, "--workspace")
}

// sole is the only slug. With none, the error is count(0); with several,
// count(n) says how many, and the error how to pick.
func sole(slugs []string, count func(n int) string, flag string) (string, error) {
	switch len(slugs) {
	case 0:
		return "", &ChoiceError{Message: count(0), Kind: ErrNone}
	case 1:
		return slugs[0], nil
	}
	return "", &ChoiceError{
		Message: fmt.Sprintf("%s; pass %s %s (or %s)", count(len(slugs)), flag, slugs[0], strings.Join(slugs[1:], ", ")),
		Kind:    ErrAmbiguous,
	}
}

func first(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// ErrBadRef is a reference that names neither a scan nor a finding.
var ErrBadRef = errors.New("not a reference")

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// prefixRe is an id's first eight or more characters, in either case.
var prefixRe = regexp.MustCompile(`^[0-9a-fA-F]{8}[0-9a-fA-F-]{0,28}$`)

// IsFullID reports whether id is a whole id as Vora writes it, so that
// writes and the live stream can use it without looking it up.
func IsFullID(id string) bool { return uuidRe.MatchString(id) }

// ParseScan reads a scan's id or its first eight or more characters, or its web address (<origin>/scans/<id>)
// on the Vora at origin.
func ParseScan(ref, origin string) (string, error) { return parseRef(ref, origin, "scan") }

// ParseFinding reads a finding's id or its first eight or more characters, or its web address
// (<origin>/findings/<id>) on the Vora at origin.
func ParseFinding(ref, origin string) (string, error) { return parseRef(ref, origin, "finding") }

// BadRefError says what a reference should have been; it matches ErrBadRef.
type BadRefError struct{ Message string }

func (e *BadRefError) Error() string { return e.Message }

// Is matches ErrBadRef.
func (e *BadRefError) Is(target error) bool { return target == ErrBadRef }

func parseRef(ref, origin, kind string) (string, error) {
	if prefixRe.MatchString(ref) {
		return ref, nil
	}
	u, err := url.Parse(ref)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", &BadRefError{fmt.Sprintf("%q isn't a %s id or a %s's web address", ref, kind, kind)}
	}
	if o := strings.ToLower(u.Scheme + "://" + u.Host); o != origin {
		return "", &BadRefError{fmt.Sprintf("that %s is on %s, but the Vora in use is %s; pass --url %s", kind, o, origin, o)}
	}
	segments := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	if len(segments) != 2 || segments[0] != kind+"s" || !uuidRe.MatchString(segments[1]) {
		first := segments[0]
		if first == "" {
			first = "…"
		}
		return "", &BadRefError{fmt.Sprintf("%q isn't a %s's web address", origin+"/"+first+"/…", kind)}
	}
	return segments[1], nil
}

// id is a Vora.Id: twelve characters from an alphabet without 0, 1, I, O
// and l.
var idRe = regexp.MustCompile(`^[2-9A-HJ-NP-Za-km-z]{12}$`)

// IsID reports whether s is shaped like a Vora id.
func IsID(s string) bool { return idRe.MatchString(s) }

// isSlug reports whether s can be a slug in a path: no slash, and not a
// dot segment.
func isSlug(s string) bool { return !strings.Contains(s, "/") && s != "." && s != ".." }
