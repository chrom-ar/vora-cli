package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestMe(t *testing.T) {
	const body = `{"user":{"id":"UsrAda7Kq2Xp","name":"Ada","last_name":"Lovelace","email":"ada@example.com"},"token":{"name":"laptop","access":"write","agent":true,"organization":null},"organizations":[{"slug":"acme","name":"Acme","role":"admin","locale":"es"}]}`
	f := newFake(t, map[string][]*answer{"GET /me": {ok(body)}})
	c, _ := f.client(t)
	me, raw, err := c.Me(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if me.User.FullName() != "Ada Lovelace" || me.Token.Name != "laptop" || me.Token.Access != "write" || !me.Token.Agent || me.Token.Organization != "" {
		t.Errorf("me = %+v", me)
	}
	if len(me.Organizations) != 1 || me.Organizations[0].Slug != "acme" || me.Organizations[0].Locale != "es" {
		t.Errorf("organizations = %+v", me.Organizations)
	}
	if string(raw) != body {
		t.Errorf("raw = %s, want Vora's answer as is", raw)
	}
}

// Neither list is paged: every item comes back, and Vora's answer as is.
func TestOrgsAndWorkspacesReturnEverything(t *testing.T) {
	f := newFake(t, map[string][]*answer{
		"GET /orgs":                 {ok(`{"data":[{"slug":"acme","name":"Acme","role":"admin","locale":"en"},{"slug":"globex","name":"Globex","role":"member","locale":"es"}],"next_cursor":null}`)},
		"GET /orgs/acme/workspaces": {ok(`{"data":[{"id":"WspApi7mQ2vR","slug":"api","name":"API"}],"next_cursor":null}`)},
	})
	c, _ := f.client(t)
	orgs, raw, err := c.Orgs(context.Background())
	if err != nil || len(orgs) != 2 || orgs[1].Slug != "globex" || orgs[1].Role != "member" {
		t.Fatalf("orgs = %+v, %v", orgs, err)
	}
	if !strings.HasSuffix(string(raw), `"next_cursor":null}`) {
		t.Errorf("raw = %s", raw)
	}
	ws, _, err := c.Workspaces(context.Background(), "acme")
	if err != nil || len(ws) != 1 || ws[0].Slug != "api" || ws[0].ID != "WspApi7mQ2vR" || ws[0].Name != "API" {
		t.Fatalf("workspaces = %+v, %v", ws, err)
	}
}

// Should Vora start paging a list, that is an error, not a silent
// first page.
func TestAPagedListIsRefused(t *testing.T) {
	f := newFake(t, map[string][]*answer{"GET /orgs": {ok(`{"data":[{"slug":"acme"}],"next_cursor":"c1"}`)}})
	c, _ := f.client(t)
	_, _, err := c.Orgs(context.Background())
	e := asError(t, err)
	if e.Code != "http_error" || !strings.Contains(e.Message, "more pages") {
		t.Errorf("error = %+v", e)
	}
}

func TestOneOrganizationAndOneWorkspace(t *testing.T) {
	f := newFake(t, map[string][]*answer{
		"GET /orgs/acme":                {ok(`{"slug":"acme","name":"Acme","role":"admin","locale":"en"}`)},
		"GET /orgs/acme/workspaces/api": {ok(`{"id":"WspApi7mQ2vR","slug":"api","name":"API"}`)},
		"GET /orgs/nope":                {v1Error(404, "not_found", "That doesn't exist, or you can't see it.")},
	})
	c, _ := f.client(t)
	o, raw, err := c.Org(context.Background(), "acme")
	if err != nil || o.Name != "Acme" || o.Role != "admin" || !strings.HasPrefix(string(raw), `{"slug":"acme"`) {
		t.Fatalf("org = %+v, %s, %v", o, raw, err)
	}
	w, _, err := c.Workspace(context.Background(), "acme", "api")
	if err != nil || w.Slug != "api" {
		t.Fatalf("workspace = %+v, %v", w, err)
	}
	if _, _, err := c.Org(context.Background(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown organization: %v, want ErrNotFound", err)
	}
}

// A slug is one path segment, whatever it holds.
func TestPathsEscapeSlugs(t *testing.T) {
	f := newFake(t, map[string][]*answer{"GET /orgs/a%2Fb/workspaces/c%20d": {ok(`{"slug":"c d"}`)}})
	c, _ := f.client(t)
	if _, _, err := c.Workspace(context.Background(), "a/b", "c d"); err != nil {
		t.Fatal(err)
	}
}

func TestStartLogin(t *testing.T) {
	const code = `{"device_code":"dc_test_device_code","user_code":"WDJB-MJHT","expires_in":600,"interval":5,"verification_uri":"http://vora.test/users/settings/device","verification_uri_complete":"http://vora.test/users/settings/device?code=WDJBMJHT"}`
	t.Run("the code and the page come from the answer", func(t *testing.T) {
		f := newFake(t, map[string][]*answer{"POST /login/device": {ok(code)}})
		c, _ := f.client(t)
		d, err := c.StartLogin(context.Background(), "vora dev on test-host", false)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.calls[0].Body; got != `{"agent":false,"client_name":"vora dev on test-host"}` {
			t.Errorf("body = %s", got)
		}
		if d.UserCode != "WDJB-MJHT" || d.Interval != 5 || d.ExpiresIn != 600 || d.DeviceCode.Reveal() != "dc_test_device_code" {
			t.Errorf("code = %+v", d)
		}
		if d.VerificationURI != "http://vora.test/users/settings/device" || d.VerificationURIComplete != "http://vora.test/users/settings/device?code=WDJBMJHT" {
			t.Errorf("page = %+v", d)
		}
	})
	t.Run("agent asks for an agent's token", func(t *testing.T) {
		f := newFake(t, map[string][]*answer{"POST /login/device": {ok(code)}})
		c, _ := f.client(t)
		if _, err := c.StartLogin(context.Background(), "vora dev on test-host", true); err != nil {
			t.Fatal(err)
		}
		if got := f.calls[0].Body; got != `{"agent":true,"client_name":"vora dev on test-host"}` {
			t.Errorf("body = %s", got)
		}
	})
	t.Run("an answer that isn't a Vora's", func(t *testing.T) {
		f := newFake(t, map[string][]*answer{"POST /login/device": {ok(`{"ok":true}`)}})
		c, _ := f.client(t)
		_, err := c.StartLogin(context.Background(), "vora dev on test-host", false)
		if e := asError(t, err); e.Message != "Vora's login answer is missing fields; is this a Vora URL?" {
			t.Errorf("error = %+v", e)
		}
	})
}

func TestPollLogin(t *testing.T) {
	t.Run("approved", func(t *testing.T) {
		f := newFake(t, map[string][]*answer{"POST /login/token": {ok(`{"token":"vorap_test_token_laptop","user":{"id":"UsrAda7Kq2Xp","name":"Ada","last_name":"Lovelace","email":"ada@example.com"}}`)}})
		c, _ := f.client(t)
		g, err := c.PollLogin(context.Background(), "dc_test_device_code")
		if err != nil {
			t.Fatal(err)
		}
		if got := f.calls[0].Body; got != `{"device_code":"dc_test_device_code"}` {
			t.Errorf("body = %s", got)
		}
		if g.Token.Reveal() != "vorap_test_token_laptop" || g.User.Email != "ada@example.com" {
			t.Errorf("grant = %+v", g)
		}
	})
	t.Run("still waiting", func(t *testing.T) {
		f := newFake(t, map[string][]*answer{"POST /login/token": {{status: 400, body: `{"error":"authorization_pending"}`}}})
		c, _ := f.client(t)
		_, err := c.PollLogin(context.Background(), "dc_test_device_code")
		if e := asError(t, err); e.Status != 400 || e.Code != "authorization_pending" {
			t.Errorf("error = %+v", e)
		}
	})
	t.Run("no token", func(t *testing.T) {
		f := newFake(t, map[string][]*answer{"POST /login/token": {ok(`{"user":{}}`)}})
		c, _ := f.client(t)
		_, err := c.PollLogin(context.Background(), "dc_test_device_code")
		if e := asError(t, err); e.Message != "Vora's login answer has no token." {
			t.Errorf("error = %+v", e)
		}
	})
}

// The device code and the token are secrets: an answer printed or
// encoded never shows them.
func TestLoginAnswersRedactTheirSecrets(t *testing.T) {
	d := DeviceCode{DeviceCode: "dc_secret", UserCode: "ABCD-EFGH"}
	if b, _ := json.Marshal(d); strings.Contains(string(b), "dc_secret") || !strings.Contains(string(b), `"ABCD-EFGH"`) {
		t.Errorf("json = %s", b)
	}
	if got := fmt.Sprintf("%+v", d); strings.Contains(got, "dc_secret") {
		t.Errorf("printed %s", got)
	}
	g := Grant{Token: "vorap_secret", User: User{Email: "a@x.test"}}
	if b, _ := json.Marshal(g); strings.Contains(string(b), "vorap_secret") || !strings.Contains(string(b), "a@x.test") {
		t.Errorf("json = %s", b)
	}
}

func TestFullName(t *testing.T) {
	for _, tt := range []struct {
		u    User
		want string
	}{
		{User{Name: "Ada", LastName: "Lovelace"}, "Ada Lovelace"},
		{User{Name: "Ada"}, "Ada"},
		{User{LastName: "Lovelace"}, "Lovelace"},
		{User{}, ""},
	} {
		if got := tt.u.FullName(); got != tt.want {
			t.Errorf("%+v.FullName() = %q, want %q", tt.u, got, tt.want)
		}
	}
}
