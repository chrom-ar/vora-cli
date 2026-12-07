package target

import (
	"context"
	"errors"
	"testing"

	"github.com/chrom-ar/vora-cli/internal/api"
)

// fakeAPI has the organizations and, per organization, the workspaces
// given, and counts what it is asked.
type fakeAPI struct {
	orgs       []string
	workspaces map[string][]string
	meCalls    int
	wsCalls    int
}

func (f *fakeAPI) Me(context.Context) (*api.Me, []byte, error) {
	f.meCalls++
	me := &api.Me{}
	for _, slug := range f.orgs {
		me.Organizations = append(me.Organizations, api.Organization{Slug: slug})
	}
	return me, nil, nil
}

func (f *fakeAPI) Workspaces(_ context.Context, org string) ([]api.Workspace, []byte, error) {
	f.wsCalls++
	var ws []api.Workspace
	for _, slug := range f.workspaces[org] {
		ws = append(ws, api.Workspace{Slug: slug})
	}
	return ws, nil, nil
}

// The organization: --org, VORA_ORG, the default, then the only one;
// otherwise an error that says what to do.
func TestOrg(t *testing.T) {
	ctx := context.Background()
	two := &fakeAPI{orgs: []string{"acme", "globex"}}
	r := &Resolver{API: two, FlagOrg: "flag", EnvOrg: "env", Default: Default{Org: "def"}}
	if got, err := r.Org(ctx); err != nil || got != "flag" {
		t.Fatalf("Org() = %q, %v; want flag", got, err)
	}
	if got, err := (&Resolver{API: two, EnvOrg: " env ", Default: Default{Org: "def"}}).Org(ctx); err != nil || got != "env" {
		t.Fatalf("Org() = %q, %v; want env", got, err)
	}
	if got, err := (&Resolver{API: two, Default: Default{Org: "def"}}).Org(ctx); err != nil || got != "def" {
		t.Fatalf("Org() = %q, %v; want def", got, err)
	}
	if two.meCalls != 0 {
		t.Error("asked /me though the organization was given")
	}

	one := &fakeAPI{orgs: []string{"acme"}}
	r = &Resolver{API: one}
	if got, err := r.Org(ctx); err != nil || got != "acme" {
		t.Fatalf("Org() = %q, %v; want the only one", got, err)
	}
	_, _ = r.Org(ctx)
	if one.meCalls != 1 {
		t.Errorf("/me asked %d times, want once", one.meCalls)
	}

	_, err := (&Resolver{API: two}).Org(ctx)
	if !errors.Is(err, ErrAmbiguous) || err.Error() != "you're in 2 organizations; pass --org acme (or globex)" {
		t.Errorf("several: %v", err)
	}
	_, err = (&Resolver{API: &fakeAPI{}}).Org(ctx)
	if !errors.Is(err, ErrNone) || err.Error() != "you're in no organizations" {
		t.Errorf("none: %v", err)
	}
	_, err = (&Resolver{API: two, FlagOrg: "a/b"}).Org(ctx)
	if !errors.Is(err, ErrBadSlug) || err.Error() != `"a/b" isn't a slug` {
		t.Errorf("a slash: %v", err)
	}
	for _, dots := range []string{".", ".."} {
		if _, err := (&Resolver{API: two, FlagOrg: dots}).Org(ctx); !errors.Is(err, ErrBadSlug) {
			t.Errorf("org %q: %v, want ErrBadSlug", dots, err)
		}
		if _, err := (&Resolver{API: two, FlagOrg: "acme", FlagWorkspace: dots}).Tenant(ctx); !errors.Is(err, ErrBadSlug) {
			t.Errorf("workspace %q: %v, want ErrBadSlug", dots, err)
		}
	}
}

// The workspace: --workspace, VORA_WORKSPACE, the default while its
// organization is the one in use, then the only one.
func TestWorkspace(t *testing.T) {
	ctx := context.Background()
	f := &fakeAPI{orgs: []string{"acme", "globex"}, workspaces: map[string][]string{"acme": {"api", "web"}, "globex": {"site"}}}
	def := Default{Org: "acme", Workspace: "api"}
	for _, tc := range []struct {
		name string
		r    *Resolver
		want string
	}{
		{"--workspace", &Resolver{API: f, Default: def, FlagWorkspace: "flag", EnvWorkspace: "env"}, "flag"},
		{"VORA_WORKSPACE, trimmed", &Resolver{API: f, Default: def, EnvWorkspace: " env "}, "env"},
		{"the default", &Resolver{API: f, Default: def}, "api"},
	} {
		if got, err := tc.r.Tenant(ctx); err != nil || got != (Tenant{Org: "acme", Workspace: tc.want}) {
			t.Errorf("%s: Tenant() = %+v, %v; want acme/%s", tc.name, got, err, tc.want)
		}
	}
	if f.wsCalls != 0 {
		t.Error("asked for workspaces though the workspace was given")
	}

	// Another organization: the default's workspace doesn't follow.
	r := &Resolver{API: f, FlagOrg: "globex", Default: def}
	if got, err := r.Tenant(ctx); err != nil || got != (Tenant{Org: "globex", Workspace: "site"}) {
		t.Fatalf("Tenant() = %+v, %v; want globex/site, the only one", got, err)
	}

	r = &Resolver{API: f, FlagOrg: "acme", Default: Default{Org: "globex", Workspace: "site"}}
	_, err := r.Tenant(ctx)
	if !errors.Is(err, ErrAmbiguous) || err.Error() != "acme has 2 workspaces; pass --workspace api (or web)" {
		t.Errorf("several: %v", err)
	}
	_, err = (&Resolver{API: &fakeAPI{orgs: []string{"acme"}}}).Tenant(ctx)
	if !errors.Is(err, ErrNone) || err.Error() != "acme has no workspace you're a member of" {
		t.Errorf("none: %v", err)
	}
	_, err = (&Resolver{API: f, FlagOrg: "acme", FlagWorkspace: "a/b"}).Tenant(ctx)
	if !errors.Is(err, ErrBadSlug) || err.Error() != `"a/b" isn't a slug` {
		t.Errorf("a slash: %v", err)
	}

	// Each is resolved once.
	once := &fakeAPI{orgs: []string{"acme"}, workspaces: map[string][]string{"acme": {"api"}}}
	r = &Resolver{API: once}
	_, _ = r.Tenant(ctx)
	_, _ = r.Org(ctx)
	_, _ = r.Tenant(ctx)
	if once.meCalls != 1 || once.wsCalls != 1 {
		t.Errorf("asked /me %d times and workspaces %d times, want once each", once.meCalls, once.wsCalls)
	}
}

// A scan or a finding is its UUID, or its web address on the Vora in use.
func TestParseRefs(t *testing.T) {
	const origin = "http://vora.test"
	const id = "0f81d935-f69b-47e2-9da3-2e5f54f5e7f0"
	for name, parse := range map[string]func(string, string) (string, error){"scan": ParseScan, "finding": ParseFinding} {
		other := "findings"
		if name == "finding" {
			other = "scans"
		}
		for ref, want := range map[string]string{
			id:                                       id,
			origin + "/" + name + "s/" + id:          id,
			origin + "/" + name + "s/" + id + "/":    id,
			origin + "/" + name + "s/" + id + "?x=1": id,
			"0f81d935":                               "0f81d935",
			"0F81D935-f6":                            "0F81D935-f6",
		} {
			if got, err := parse(ref, origin); err != nil || got != want {
				t.Errorf("%s: %q = %q, %v; want %q", name, ref, got, err, want)
			}
		}
		for ref, msg := range map[string]string{
			"nope":                                  `"nope" isn't a ` + name + ` id or a ` + name + `'s web address`,
			"0f81d93":                               `"0f81d93" isn't a ` + name + ` id or a ` + name + `'s web address`,
			"0f81d93g":                              `"0f81d93g" isn't a ` + name + ` id or a ` + name + `'s web address`,
			"-0f81d935":                             `"-0f81d935" isn't a ` + name + ` id or a ` + name + `'s web address`,
			origin + "/" + name + "s/0f81d935":      `"` + origin + "/" + name + `s/…" isn't a ` + name + `'s web address`,
			origin + "/" + other + "/" + id:         `"` + origin + "/" + other + `/…" isn't a ` + name + `'s web address`,
			"https://evil.test/" + name + "s/" + id: "that " + name + " is on https://evil.test, but the Vora in use is " + origin + "; pass --url https://evil.test",
		} {
			if _, err := parse(ref, origin); !errors.Is(err, ErrBadRef) || err.Error() != msg {
				t.Errorf("%s: %q = %v; want %q", name, ref, err, msg)
			}
		}
	}
}

func TestIsFullID(t *testing.T) {
	for s, want := range map[string]bool{
		"0f81d935-f69b-47e2-9da3-2e5f54f5e7f0": true,
		"0F81D935-F69B-47E2-9DA3-2E5F54F5E7F0": false,
		"0f81d935":                             false,
	} {
		if got := IsFullID(s); got != want {
			t.Errorf("IsFullID(%q) = %v, want %v", s, got, want)
		}
	}
}
