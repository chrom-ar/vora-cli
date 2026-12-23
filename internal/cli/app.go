package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/auth"
	"github.com/chrom-ar/vora-cli/internal/render"
	"github.com/chrom-ar/vora-cli/internal/target"
	"time"
)

// DefaultURL is the Vora used when nothing says which.
const DefaultURL = "https://app.vora.chrom.ar"

// app is one run of vora: its environment, global flags, and what it
// worked out along the way.
type app struct {
	env      Env
	flags    globalFlags
	logger   *slog.Logger
	noNotice bool // The command said whether there's a newer vora already.

	cfg       *auth.Config
	store     auth.TokenStore
	session   *session
	chooser   *target.Resolver
	tenant    *target.Tenant
	forbidden string
	// jsonLines prints each JSON document on one line, for a command
	// that prints several.
	jsonLines bool
	// namesOne: the command names a scan or a finding, so a 404 may be
	// about it rather than the organization.
	namesOne bool
}

type globalFlags struct {
	url, org, workspace, lang          string
	json, yes, quiet, verbose, noColor bool
}

func (a *app) applyEnvironment() {
	if a.env.Getenv("VORA_DEBUG") == "1" {
		a.flags.verbose = true
	}
	if a.env.Getenv("NO_COLOR") != "" {
		a.flags.noColor = true
	}
	level := slog.Level(100) // Off: nothing is logged unless asked.
	if a.flags.verbose {
		level = slog.LevelDebug
	}
	a.logger = slog.New(slog.NewTextHandler(a.env.Stderr, &slog.HandlerOptions{Level: level}))
}

func (a *app) dir() string { return filepath.Join(a.env.ConfigDir, "vora") }

func (a *app) configPath() string { return filepath.Join(a.dir(), "config.json") }

// config is vora's settings and where tokens are kept.
func (a *app) config() (*auth.Config, auth.TokenStore, error) {
	if a.cfg != nil {
		return a.cfg, a.store, nil
	}
	if a.env.ConfigDir == "" {
		return nil, nil, errors.New("can't find your config directory to keep the token in")
	}
	cfg, err := auth.LoadConfig(a.configPath())
	if err != nil {
		return nil, nil, err
	}
	warn := func(s string) { fmt.Fprintf(a.env.Stderr, "warning: %s\n", s) }
	file := &auth.FileStore{Path: filepath.Join(a.dir(), "tokens.json"), Warn: warn}
	store := &auth.Store{
		Keyring: a.env.Keyring,
		File:    file,
		Notice: func(path string) {
			fmt.Fprintf(a.env.Stderr, "No keychain found: the token is kept in %s, readable only by you.\n", path)
		},
	}
	a.cfg, a.store = &cfg, store
	return a.cfg, store, nil
}

// session is the Vora in use, the token for it and where it came
// from, and the language asked for.
type session struct {
	url     string
	token   api.Token
	fromEnv bool
	lang    string
}

// resolve works out the session: URL from --url, VORA_URL, the last
// login, the default; token from VORA_TOKEN, else the one stored
// for that URL (may be empty).
func (a *app) resolve() (*session, error) {
	if a.session != nil {
		return a.session, nil
	}
	s := &session{}
	lang := strings.TrimSpace(a.flags.lang)
	if lang == "" {
		lang = strings.TrimSpace(a.env.Getenv("VORA_LANG"))
	}
	if lang != "" && lang != "en" && lang != "es" {
		return nil, usageError{fmt.Errorf("unknown language %q: use en or es", lang)}
	}
	s.lang = lang

	cfg, store, err := a.config()
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(a.flags.url)
	if raw == "" {
		raw = strings.TrimSpace(a.env.Getenv("VORA_URL"))
	}
	switch {
	case raw != "":
		if s.url, err = api.OriginOf(raw); err != nil {
			return nil, usageError{err}
		}
	case cfg.URL != "":
		s.url = cfg.URL
	default:
		s.url = DefaultURL
	}

	if t := strings.TrimSpace(a.env.Getenv("VORA_TOKEN")); t != "" {
		s.token, s.fromEnv = api.Token(t), true
	} else {
		tok, err := store.Get(s.url)
		if err != nil && !errors.Is(err, auth.ErrNoToken) {
			return nil, err
		}
		s.token = tok
	}
	a.session = s
	return s, nil
}

// notSignedIn is the error for a Vora without a token.
type notSignedIn struct{ url string }

func (e notSignedIn) Error() string { return fmt.Sprintf("not signed in to %s.", e.url) }

func (a *app) userAgent() string {
	return fmt.Sprintf("vora/%s (%s; %s)", a.env.Build.Version, runtime.GOOS, runtime.GOARCH)
}

// newClient returns an API client for url with tok (which may be empty).
func (a *app) newClient(url string, tok api.Token, lang string) (*api.Client, error) {
	c, err := api.New(api.Options{
		URL:        url,
		Token:      tok,
		Lang:       lang,
		UserAgent:  a.userAgent(),
		HTTPClient: a.env.HTTPClient,
		Logger:     a.logger,
		Sleep:      a.env.Sleep,
	})
	if err != nil {
		return nil, usageError{err}
	}
	return c, nil
}

// client is a signed-in client for the session.
func (a *app) client() (*api.Client, *session, error) {
	s, err := a.resolve()
	if err != nil {
		return nil, nil, err
	}
	if s.token == "" {
		return nil, nil, notSignedIn{s.url}
	}
	if !s.fromEnv {
		a.warnExpiry(s.url)
	}
	c, err := a.newClient(s.url, s.token, s.lang)
	return c, s, err
}

// defaultFor is what vora use chose for the Vora at url.
func (a *app) defaultFor(url string) (auth.Default, bool) {
	cfg, _, err := a.config()
	if err != nil || cfg.Defaults == nil {
		return auth.Default{}, false
	}
	d, ok := cfg.Defaults[url]
	return d, ok
}

// printJSON writes Vora's JSON as is.
func (a *app) printJSON(raw []byte) error {
	if a.jsonLines {
		return a.jsonLine(raw)
	}
	return render.JSON(a.env.Stdout, raw)
}

// printRaw is --json for several answers put together, each one's JSON as
// Vora sent it.
func (a *app) printRaw(answers any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(answers); err != nil {
		return err
	}
	return a.printJSON(b.Bytes())
}

// out writes a result line to stdout.
func (a *app) out(format string, args ...any) { fmt.Fprintf(a.env.Stdout, format+"\n", args...) }

// progress writes to stderr unless --quiet.
func (a *app) progress(format string, args ...any) {
	if !a.flags.quiet {
		fmt.Fprintf(a.env.Stderr, format+"\n", args...)
	}
}

// warn writes a warning to stderr, even with --quiet.
func (a *app) warn(format string, args ...any) {
	fmt.Fprintf(a.env.Stderr, "warning: "+format+"\n", args...)
}

// resolver chooses the organization and workspace for c.
func (a *app) resolver(c *api.Client) *target.Resolver {
	if a.chooser != nil {
		return a.chooser
	}
	d, _ := a.defaultFor(c.Origin())
	r := &target.Resolver{
		API: c, FlagOrg: a.flags.org, FlagWorkspace: a.flags.workspace,
		EnvOrg: a.env.Getenv("VORA_ORG"), EnvWorkspace: a.env.Getenv("VORA_WORKSPACE"),
		Default: d,
	}
	a.chooser = r
	return r
}

// inOrg is a signed-in client and the organization to work on.
func (a *app) inOrg(ctx context.Context) (*api.Client, string, error) {
	c, _, err := a.client()
	if err != nil {
		return nil, "", err
	}
	org, err := a.resolver(c).Org(ctx)
	if err != nil {
		return nil, "", err
	}
	return c, org, nil
}

// inWorkspace is a signed-in client and the organization and workspace a
// command works on.
func (a *app) inWorkspace(ctx context.Context) (*api.Tenant, error) {
	c, _, err := a.client()
	if err != nil {
		return nil, err
	}
	t, err := a.resolver(c).Tenant(ctx)
	if err != nil {
		return nil, err
	}
	a.tenant = &t
	return c.In(t.Org, t.Workspace), nil
}

func (a *app) loc() *time.Location { return cmp.Or(a.env.Location, time.Local) }

// shortID is the first eight characters of an id, for tables and lines;
// Vora's text, it is made safe.
func shortID(id string) string {
	r := []rune(render.Safe(id))
	return string(r[:min(len(r), 8)])
}

// scanRef is the scan a command line names: its id or a prefix of it,
// or its web address
// on the Vora in use.
func (a *app) scanRef(ref string) (string, error) {
	return a.ref(ref, target.ParseScan)
}

// findingRef is the finding a command line names, the same way.
func (a *app) findingRef(ref string) (string, error) {
	return a.ref(ref, target.ParseFinding)
}

// fullScanID is the whole id of the scan id names, looked up when id
// is a prefix: writes and the live stream need it.
func fullScanID(ctx context.Context, tr *api.Tenant, id string) (string, error) {
	if target.IsFullID(id) {
		return id, nil
	}
	s, _, err := tr.Scan(ctx, id)
	if err != nil {
		return "", err
	}
	return s.ID, nil
}

// fullFindingID is fullScanID for a finding.
func fullFindingID(ctx context.Context, tr *api.Tenant, id string) (string, error) {
	if target.IsFullID(id) {
		return id, nil
	}
	f, _, err := tr.Finding(ctx, id)
	if err != nil {
		return "", err
	}
	return f.ID, nil
}

func (a *app) ref(ref string, parse func(string, string) (string, error)) (string, error) {
	s, err := a.resolve()
	if err != nil {
		return "", err
	}
	id, err := parse(ref, s.url)
	if err != nil {
		return "", usageError{err}
	}
	a.namesOne = true
	return id, nil
}
