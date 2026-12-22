package api

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

const wsPath = "/orgs/acme/workspaces/produccion"

func TestFindingNewKeys(t *testing.T) {
	tr, _ := tenant(t, map[string][]*answer{
		"POST " + wsPath + "/findings/3f1c9a52/resolve": {ok(body(t, "findings.resolve.ok"))},
	})
	f, _, err := tr.ResolveFinding(context.Background(), "3f1c9a52", "Patched in !42", "")
	if err != nil {
		t.Fatal(err)
	}
	if f.UpdatedAt == "" || f.StatusActor == nil || f.StatusActor.ID != "UsrAnax7Kq2X" || f.PullRequest != nil || f.Status != "fixed" {
		t.Errorf("finding = %+v", f)
	}
}

func TestResolveSendsReason(t *testing.T) {
	tr, f := tenant(t, map[string][]*answer{
		"POST " + wsPath + "/findings/3f1c9a52/resolve": {ok(body(t, "findings.resolve.ok")), ok(body(t, "findings.resolve.ok"))},
	})
	ctx := context.Background()
	if _, _, err := tr.ResolveFinding(ctx, "3f1c9a52", "Patched in !42", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tr.ResolveFinding(ctx, "3f1c9a52", "", ""); err != nil {
		t.Fatal(err)
	}
	if f.calls[0].Body != `{"reason":"Patched in !42"}` || f.calls[1].Body != `{}` {
		t.Errorf("bodies = %s, %s", f.calls[0].Body, f.calls[1].Body)
	}
}

func TestDismissWithRule(t *testing.T) {
	tr, f := tenant(t, map[string][]*answer{
		"POST " + wsPath + "/findings/3f1c9a52/dismiss": {ok(body(t, "findings.dismiss.rule.ok")), ok(body(t, "findings.dismiss.rule.ok"))},
	})
	ctx := context.Background()
	d, _, err := tr.DismissFinding(ctx, "3f1c9a52", Dismissal{Reason: "Scripts under db/seeds only run against local databases", Code: "false_positive", Rule: true})
	if err != nil || d.Rule == nil || d.Rule.Kind != "exact_anchor" || d.Rule.FilePath != "lib/app/shell.ex" || d.Status != "dismissed" {
		t.Fatalf("dismissed = %+v, %v", d, err)
	}
	if _, _, err := tr.DismissFinding(ctx, "3f1c9a52", Dismissal{Reason: "r", Code: "duplicate"}); err != nil {
		t.Fatal(err)
	}
	if want := `{"reason":"Scripts under db/seeds only run against local databases","reason_code":"false_positive","rule":true}`; f.calls[0].Body != want {
		t.Errorf("body = %s", f.calls[0].Body)
	}
	if want := `{"reason":"r","reason_code":"duplicate"}`; f.calls[1].Body != want {
		t.Errorf("body = %s", f.calls[1].Body)
	}
}

func TestRuleRoutes(t *testing.T) {
	const id = "5e1a2b3c-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	tr, f := tenant(t, map[string][]*answer{
		"GET " + wsPath + "/rules":                      {ok(body(t, "rules.list.ok"))},
		"GET " + wsPath + "/rules/" + id:                {ok(body(t, "rules.show.ok"))},
		"POST " + wsPath + "/rules":                     {{status: http.StatusCreated, body: body(t, "rules.create.ok")}},
		"PATCH " + wsPath + "/rules/" + id:              {ok(body(t, "rules.show.ok"))},
		"POST " + wsPath + "/rules/" + id + "/retire":   {ok(body(t, "rules.retire.ok")), {status: http.StatusConflict, body: body(t, "rules.retire.retired")}},
		"POST " + wsPath + "/rules/" + id + "/activate": {{status: http.StatusConflict, body: body(t, "rules.activate.not_proposed")}},
		"POST " + wsPath + "/rules/" + id + "/exclude":  {ok(body(t, "rules.show.ok"))},
		"POST " + wsPath + "/rules/" + id + "/include":  {ok(body(t, "rules.show.ok"))},
	})
	ctx := context.Background()
	page, err := tr.Rules(ctx, Query{"status": {"active"}}, false)
	if err != nil || len(page.Items) == 0 || page.Items[0].ID == "" {
		t.Fatalf("rules = %+v, %v", page, err)
	}
	r, raw, err := tr.Rule(ctx, id)
	if err != nil || r.Statement != "Scripts under db/seeds only run against local databases" || r.Repository != nil || raw == nil || r.Raw == nil {
		t.Fatalf("rule = %+v, %v", r, err)
	}
	if r, _, err = tr.CreateRule(ctx, map[string]any{"kind": "file_glob", "file_glob": "db/seeds/**", "reason": "Throwaway passwords for local databases, never loaded in production"}); err != nil || r.Kind != "file_glob" {
		t.Fatalf("create = %+v, %v", r, err)
	}
	if _, _, err = tr.UpdateRule(ctx, id, map[string]any{"category": nil}); err != nil {
		t.Fatal(err)
	}
	if r, _, err = tr.RetireRule(ctx, id, "No longer true"); err != nil || r.Status != "retired" {
		t.Fatalf("retire = %+v, %v", r, err)
	}
	var apiErr *Error
	if _, _, err = tr.RetireRule(ctx, id, "Again"); !errors.As(err, &apiErr) || apiErr.Code != "retired" || apiErr.Status != http.StatusConflict {
		t.Errorf("retire again = %v", err)
	}
	if _, _, err = tr.ActivateRule(ctx, id); !errors.As(err, &apiErr) || apiErr.Code != "not_proposed" {
		t.Errorf("activate = %v", err)
	}
	if _, _, err = tr.ExcludeRule(ctx, id, "RepApi7Kq2Xp", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err = tr.IncludeRule(ctx, id, "RepApi7Kq2Xp"); err != nil {
		t.Fatal(err)
	}
	for i, want := range map[int]string{
		2: `{"file_glob":"db/seeds/**","kind":"file_glob","reason":"Throwaway passwords for local databases, never loaded in production"}`,
		3: `{"category":null}`,
		4: `{"reason":"No longer true"}`,
		6: `{}`,
		7: `{"repository_id":"RepApi7Kq2Xp"}`,
		8: `{"repository_id":"RepApi7Kq2Xp"}`,
	} {
		if f.calls[i].Body != want {
			t.Errorf("call %d body = %s, want %s", i, f.calls[i].Body, want)
		}
	}
}

func TestRuleText(t *testing.T) {
	twelve, fourteen := 12, 14
	for _, c := range []struct {
		r    Rule
		want string
	}{
		{Rule{Kind: "prose", Statement: "Tags are immutable"}, "Tags are immutable"},
		{Rule{Kind: "file_glob", FileGlob: "db/seeds/**", Reason: "WAF off"}, "db/seeds/**"},
		{Rule{Kind: "exact_anchor", FilePath: "src/app.ts", LineStart: &twelve, LineEnd: &fourteen, Category: "injection"}, "src/app.ts:12-14 (injection)"},
		{Rule{Kind: "exact_anchor", FilePath: "src/app.ts", LineStart: &twelve, LineEnd: &twelve}, "src/app.ts:12"},
	} {
		if got := c.r.Text(); got != c.want {
			t.Errorf("Text(%+v) = %q, want %q", c.r, got, c.want)
		}
	}
}
