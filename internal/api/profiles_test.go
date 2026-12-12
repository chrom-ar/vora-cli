package api

import (
	"context"
	"net/http"
	"testing"
)

func TestProfileRoutes(t *testing.T) {
	const id = "PrfDevOps7Kq2"
	h := wsPath + "/profiles"
	tr, f := tenant(t, map[string][]*answer{
		"GET " + h:                         {ok(body(t, "profiles.list.ok"))},
		"GET " + h + "/" + id:              {ok(body(t, "profiles.show.ok"))},
		"POST " + h:                        {{status: http.StatusCreated, body: body(t, "profiles.create.ok")}},
		"PATCH " + h + "/" + id:            {ok(body(t, "profiles.update.ok"))},
		"PUT " + h + "/" + id + "/members": {ok(body(t, "profiles.members.update.ok"))},
		"DELETE " + h + "/" + id:           {{status: http.StatusNoContent}},
		"GET " + wsPath + "/profile-mode":  {ok(body(t, "profiles.mode.show.ok"))},
		"PUT " + wsPath + "/profile-mode":  {ok(body(t, "profiles.mode.update.ok"))},
	})
	ctx := context.Background()
	list, _, err := tr.Profiles(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "DevOps" {
		t.Fatalf("profiles = %+v, %v", list, err)
	}
	p, _, err := tr.Profile(ctx, id)
	if err != nil || len(p.Members) != 2 || !p.Members[0].Lead || p.Members[0].Email != "ana@acme.example" ||
		len(p.Scope) != 1 || p.Scope[0].Repository != "acme/api" || len(p.Scope[0].Paths) != 2 ||
		p.StatusGate == nil || *p.StatusGate != "high" || p.Raw == nil {
		t.Fatalf("profile = %+v, %v", p, err)
	}
	if _, _, err = tr.CreateProfile(ctx, map[string]any{"name": "Quality"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = tr.UpdateProfile(ctx, id, map[string]any{"name": "Ops"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = tr.SetMembers(ctx, id, []map[string]any{{"user_id": "UsrLuis7Kq2X", "lead": true}}); err != nil {
		t.Fatal(err)
	}
	if want := `{"members":[{"lead":true,"user_id":"UsrLuis7Kq2X"}]}`; f.calls[4].Body != want {
		t.Errorf("members body = %s", f.calls[4].Body)
	}
	if err = tr.DeleteProfile(ctx, id); err != nil {
		t.Fatal(err)
	}
	if mode, _, err := tr.ProfileMode(ctx); err != nil || mode != "strict" {
		t.Errorf("mode = %q, %v", mode, err)
	}
	if mode, _, err := tr.SetProfileMode(ctx, "any"); err != nil || mode != "any" || f.calls[7].Body != `{"mode":"any"}` {
		t.Errorf("set mode = %q, %v, %s", mode, err, f.calls[7].Body)
	}
}
