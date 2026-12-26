package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func tenant(t *testing.T, routes map[string][]*answer) (*Tenant, *fake) {
	t.Helper()
	f := newFake(t, routes)
	c, _ := f.client(t)
	return c.In("acme", "produccion"), f
}

// A query key repeats for each of its values; empty ones are left out.
func TestQueryTakesRepeatedValues(t *testing.T) {
	tr, f := tenant(t, map[string][]*answer{"GET /orgs/acme/workspaces/produccion/findings": {ok(`{"data":[],"next_cursor":null}`)}})
	if _, err := tr.Findings(context.Background(), Query{"severity": {"high", "low"}, "status": {""}}, false); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[0].Query; got != "severity=high&severity=low" {
		t.Errorf("query = %q", got)
	}
}

func TestRepositoriesAndScans(t *testing.T) {
	tr, f := tenant(t, map[string][]*answer{
		"GET /orgs/acme/workspaces/produccion/repositories": {ok(`{"data":[{"id":"RepApi7Kq2Xp","provider":"github","full_name":"acme/api","default_branch":"master","status":"active","web_url":"http://vora.test/repositories/RepApi7Kq2Xp"}],"next_cursor":null}`)},
		"GET /orgs/acme/workspaces/produccion/scans":        {ok(`{"data":[{"id":"71992ec0-b1e4-4569-b4c9-b2946c3b31b1","status":"in_progress","target_kind":"push","ref":"master","head_sha":"30d3c294","repository":{"id":"RepApi7Kq2Xp","full_name":"acme/api"},"pull_request":null,"findings_count":0,"by_severity":{"high":0,"medium":0,"low":0,"info":0},"started_at":"2026-12-05T12:00:00Z","completed_at":null,"web_url":"http://vora.test/scans/71992ec0-b1e4-4569-b4c9-b2946c3b31b1"}],"next_cursor":null}`)},
	})
	repos, err := tr.Repositories(context.Background(), nil, false)
	if err != nil || len(repos.Items) != 1 || repos.Items[0].FullName != "acme/api" || repos.Items[0].Provider != "github" {
		t.Fatalf("repositories = %+v, %v", repos, err)
	}
	scans, err := tr.Scans(context.Background(), Query{"status": {"failed"}}, false)
	if err != nil || len(scans.Items) != 1 || scans.Items[0].Repository.FullName != "acme/api" || scans.Items[0].PullRequest != nil {
		t.Fatalf("scans = %+v, %v", scans, err)
	}
	if f.calls[1].Query != "status=failed" {
		t.Errorf("query = %q", f.calls[1].Query)
	}
}

// A scan read on its own says why it failed.
func TestScanOnItsOwn(t *testing.T) {
	tr, _ := tenant(t, map[string][]*answer{"GET /orgs/acme/workspaces/produccion/scans/96a53c7b-f057-4b96-8e51-619ce9f7061e": {
		ok(`{"id":"96a53c7b-f057-4b96-8e51-619ce9f7061e","status":"failed","target_kind":"push","ref":"master","repository":{"id":"RepWeb7Kq2Xq","full_name":"acme/web"},"pull_request":null,"error":"The clone timed out.","by_severity":{"high":0,"medium":0,"low":0,"info":0}}`)}})
	s, _, err := tr.Scan(context.Background(), "96a53c7b-f057-4b96-8e51-619ce9f7061e")
	if err != nil || s.Error != "The clone timed out." || !s.Over() {
		t.Fatalf("scan = %+v, %v", s, err)
	}
}

func TestScanTexts(t *testing.T) {
	pr := PullRequest{Number: 166, Title: "Stress UX v2"}
	for _, tt := range []struct {
		scan           Scan
		over           bool
		target         string
		findings       string
		findingsNoHigh string
	}{
		{Scan{Status: "in_progress", Ref: "master", HeadSHA: "30d3c2944898"}, false, "master", "0", "0"},
		{Scan{Status: "scanned", Ref: "refs/heads/master"}, true, "master", "0", "0"},
		{Scan{Status: "scanned", Ref: "feat/export", PullRequest: &pr, FindingsCount: 12, BySeverity: map[string]int{"high": 2, "medium": 4, "low": 6, "info": 0}}, true, "#166", "12 (2 high to decide)", "12"},
		{Scan{Status: "failed", HeadSHA: "5e6f7a8b9c0d1e2f3a4b"}, true, "5e6f7a8b9c0d", "0", "0"},
		{Scan{Status: "skipped"}, true, "", "0", "0"},
	} {
		s := tt.scan
		if s.Over() != tt.over || s.Target() != tt.target {
			t.Errorf("%+v: Over() = %v, Target() = %q; want %v, %q", tt.scan, s.Over(), s.Target(), tt.over, tt.target)
		}
		if got := s.FindingsText(); got != tt.findings {
			t.Errorf("FindingsText() = %q, want %q", got, tt.findings)
		}
		if s.BySeverity != nil {
			s.BySeverity["high"] = 0
			if got := s.FindingsText(); got != tt.findingsNoHigh {
				t.Errorf("FindingsText() without a high one = %q, want %q", got, tt.findingsNoHigh)
			}
		}
	}
}

func TestScanIncomplete(t *testing.T) {
	for name, tt := range map[string]struct {
		scan Scan
		want bool
	}{
		"complete":              {Scan{Status: "scanned", Coverage: &Coverage{Files: 3, Reviewed: 3}, Batches: &Batches{Total: 2, Done: 2}}, false},
		"not known":             {Scan{Status: "scanned"}, false},
		"a batch failed":        {Scan{Status: "scanned", Batches: &Batches{Total: 2, Done: 1, Failed: 1}}, true},
		"private: only numbers": {Scan{Status: "scanned", Coverage: &Coverage{Files: 3, Reviewed: 1}}, true},
		"paths":                 {Scan{Status: "scanned", Coverage: &Coverage{Files: 3, Reviewed: 3, NotReviewed: []string{"a.ex"}}}, true},
		"still running":         {Scan{Status: "in_progress", Batches: &Batches{Total: 2, Failed: 1}}, false},
	} {
		if got := tt.scan.Incomplete(); got != tt.want {
			t.Errorf("%s: Incomplete() = %v", name, got)
		}
	}
}

func TestScanStatusText(t *testing.T) {
	for want, s := range map[string]Scan{
		"scanned":                   {Status: "scanned", Batches: &Batches{Total: 2, Done: 2}},
		"scanned, 1 batch failed":   {Status: "scanned", Batches: &Batches{Total: 2, Done: 1, Failed: 1}},
		"scanned, 2 batches failed": {Status: "scanned", Batches: &Batches{Total: 2, Failed: 2}},
		"waiting for approval":      {Status: "skipped", NeedsApproval: true},
		"skipped":                   {Status: "skipped"},
	} {
		if got := s.StatusText(); got != want {
			t.Errorf("StatusText() = %q, want %q", got, want)
		}
	}
}

// A name is looked up by search and matched exactly; an id is Vora's.
func TestRepositoriesNamed(t *testing.T) {
	tr, f := tenant(t, map[string][]*answer{"GET /orgs/acme/workspaces/produccion/repositories": {ok(`{"data":[{"id":"RepApi7Kq2Xp","full_name":"acme/api"},{"id":"RepWeb7Kq2Xq","full_name":"acme/web"},{"id":"RepApi9Kq2Xr","full_name":"acme/api-old"}],"next_cursor":null}`)}})
	found, err := tr.RepositoriesNamed(context.Background(), "acme/api")
	if err != nil || len(found) != 1 || found[0].ID != "RepApi7Kq2Xp" {
		t.Fatalf("found = %+v, %v", found, err)
	}
	if got := f.calls[0].Query; got != "search=acme%2Fapi" {
		t.Errorf("query = %q", got)
	}
}

func TestStartScan(t *testing.T) {
	const started = `{"id":"ab12cd34-5678-4ef9-8a01-23456789abcd","status":"in_progress","target_kind":"schedule","ref":"master","head_sha":"5e6f7a8b","repository":{"id":"RepApi7Kq2Xp","full_name":"acme/api"},"pull_request":null,"by_severity":{"high":0,"medium":0,"low":0,"info":0}}`
	const post = "POST /orgs/acme/workspaces/produccion/scans"
	t.Run("a branch", func(t *testing.T) {
		tr, f := tenant(t, map[string][]*answer{post: {{status: http.StatusAccepted, body: started}}})
		s, _, err := tr.StartScan(context.Background(), StartScan{RepositoryID: "RepApi7Kq2Xp", Ref: "master"})
		if err != nil || s.ID != "ab12cd34-5678-4ef9-8a01-23456789abcd" || s.Status != "in_progress" {
			t.Fatalf("scan = %+v, %v", s, err)
		}
		if got := f.calls[0].Body; got != `{"ref":"master","repository_id":"RepApi7Kq2Xp"}` {
			t.Errorf("body = %s", got)
		}
	})
	t.Run("a merge request", func(t *testing.T) {
		tr, f := tenant(t, map[string][]*answer{post: {{status: http.StatusAccepted, body: started}}})
		if _, _, err := tr.StartScan(context.Background(), StartScan{RepositoryID: "RepApi7Kq2Xp", PullRequest: 166}); err != nil {
			t.Fatal(err)
		}
		if got := f.calls[0].Body; got != `{"pull_request":166,"repository_id":"RepApi7Kq2Xp"}` {
			t.Errorf("body = %s", got)
		}
	})
	t.Run("already running", func(t *testing.T) {
		tr, _ := tenant(t, map[string][]*answer{post: {{status: http.StatusConflict, body: `{"error":{"code":"scan_in_progress","message":"A scan of that commit is already queued or running.","scan_id":"71992ec0-b1e4-4569-b4c9-b2946c3b31b1"}}`}}})
		_, _, err := tr.StartScan(context.Background(), StartScan{RepositoryID: "RepApi7Kq2Xp", SHA: "30d3c2944898c9bb64c51ea4c2b1bc0a2598334f"})
		var e *Error
		if !errors.As(err, &e) || e.Status != http.StatusConflict || e.Code != "scan_in_progress" || e.ScanID != "71992ec0-b1e4-4569-b4c9-b2946c3b31b1" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("an unknown branch", func(t *testing.T) {
		tr, _ := tenant(t, map[string][]*answer{post: {{status: http.StatusUnprocessableEntity, body: `{"error":{"code":"invalid","message":"Some values aren't valid.","fields":{"ref":["No branch by that name on the repository's host."]}}}`}}})
		_, _, err := tr.StartScan(context.Background(), StartScan{RepositoryID: "RepApi7Kq2Xp", Ref: "no-such-branch"})
		var e *Error
		if !errors.As(err, &e) || e.Fields["ref"][0] != "No branch by that name on the repository's host." {
			t.Fatalf("err = %+v, %v", e, err)
		}
	})
}

func TestFindingsAndChanges(t *testing.T) {
	const id = "3f1c9a52-6b7e-4d21-9c0a-52e4b6a8d0f1"
	const one = `{"id":"` + id + `","scan_id":"0f81d935-f69b-47e2-9da3-2e5f54f5e7f0","repository_id":"RepApi7Kq2Xp","repository":{"id":"RepApi7Kq2Xp","full_name":"acme/api"},"target_kind":"push","ref":"master","head_sha":"78ce60f9","severity":"high","category":"injection","title":"User input reaches a shell","file_path":"lib/app/shell.ex","line_start":12,"line_end":14,"status":"open","status_reason":null,"status_reason_code":null,"status_changed_at":null,"inserted_at":"2026-12-05T12:00:00Z","web_url":"http://vora.test/findings/` + id + `"}`
	base := "/orgs/acme/workspaces/produccion/findings"
	tr, f := tenant(t, map[string][]*answer{
		"GET " + base: {ok(`{"data":[` + one + `],"next_cursor":null}`)},
		"GET " + base + "/" + id: {
			ok(`{"id":"` + id + `","severity":"high","status":"dismissed","status_reason":"Sanitized first","status_reason_code":"not_exploitable","explanation":"sealed","suggestion":"sealed","evidence":{},"detail":{"explanation":"Opened.","suggestion":"Escape it.","remediation_tests":["test/shell_test.exs"],"preventive_controls":["System.cmd with a list"],"evidence":{"sink":"System.shell"}}}`)},
		"POST " + base + "/" + id + "/dismiss":                          {ok(`{"id":"` + id + `","status":"dismissed","status_reason":"Sanitized first","status_reason_code":"not_exploitable"}`)},
		"POST " + base + "/" + id + "/accept":                           {ok(`{"id":"` + id + `","status":"acknowledged","status_reason":"Known"}`)},
		"POST " + base + "/bf080ece-d648-451c-8efb-0cf6a305b16a/reopen": {ok(`{"id":"bf080ece-d648-451c-8efb-0cf6a305b16a","status":"open","status_reason":null}`)},
	})
	page, err := tr.Findings(context.Background(), Query{"status": {"open"}}, false)
	if err != nil || len(page.Items) != 1 || page.Items[0].Repository.FullName != "acme/api" || page.Items[0].LineStart != 12 {
		t.Fatalf("findings = %+v, %v", page, err)
	}
	full, _, err := tr.Finding(context.Background(), id)
	if err != nil || full.StatusReasonCode != "not_exploitable" {
		t.Fatalf("finding = %+v, %v", full, err)
	}
	explanation, suggestion, tests, controls, evidence := full.Prose()
	if explanation != "Opened." || suggestion != "Escape it." || len(tests) != 1 || len(controls) != 1 || !strings.Contains(string(evidence), "System.shell") {
		t.Errorf("prose = %q, %q, %q, %q, %s", explanation, suggestion, tests, controls, evidence)
	}
	d, _, err := tr.DismissFinding(context.Background(), id, Dismissal{Reason: "Sanitized first", Code: "not_exploitable"})
	if err != nil || d.Status != "dismissed" {
		t.Fatalf("dismiss = %+v, %v", d, err)
	}
	if got := f.calls[2].Body; got != `{"reason":"Sanitized first","reason_code":"not_exploitable"}` {
		t.Errorf("body = %s", got)
	}
	a, _, err := tr.AcceptFinding(context.Background(), id, Acceptance{Reason: "Known"})
	if err != nil || a.Status != "acknowledged" || f.calls[3].Body != `{"reason":"Known"}` {
		t.Fatalf("accept = %+v, %s, %v", a, f.calls[3].Body, err)
	}
	r, _, err := tr.ReopenFinding(context.Background(), "bf080ece-d648-451c-8efb-0cf6a305b16a")
	if err != nil || r.Status != "open" || f.calls[4].Body != `{}` {
		t.Fatalf("reopen = %+v, %s, %v", r, f.calls[4].Body, err)
	}
}

func TestBranch(t *testing.T) {
	for ref, want := range map[string]string{"master": "master", "refs/heads/feat/x": "feat/x", "": ""} {
		if got := Branch(ref); got != want {
			t.Errorf("Branch(%q) = %q, want %q", ref, got, want)
		}
	}
}

// A scan or a finding keeps the JSON Vora sent, for --json.
func TestRawIsKept(t *testing.T) {
	const scanJSON = `{"id":"0f81d935-f69b-47e2-9da3-2e5f54f5e7f0","status":"scanned","extra":1}`
	var s Scan
	if err := json.Unmarshal([]byte(scanJSON), &s); err != nil || s.Status != "scanned" || string(s.Raw) != scanJSON {
		t.Errorf("scan = %+v (raw %s), %v", s, s.Raw, err)
	}
	const findingJSON = `{"id":"3f1c9a52-6b7e-4d21-9c0a-52e4b6a8d0f1","severity":"high"}`
	var f Finding
	if err := json.Unmarshal([]byte(findingJSON), &f); err != nil || f.Severity != "high" || string(f.Raw) != findingJSON {
		t.Errorf("finding = %+v (raw %s), %v", f, f.Raw, err)
	}
}

// A scan's findings, every page, oldest first.
func TestScanFindingsOldestFirst(t *testing.T) {
	tr, f := tenant(t, map[string][]*answer{"GET /orgs/acme/workspaces/produccion/findings": {
		ok(`{"data":[{"id":"c"},{"id":"b"}],"next_cursor":"next"}`),
		ok(`{"data":[{"id":"a"}],"next_cursor":null}`),
	}})
	fs, err := tr.ScanFindings(context.Background(), "0f81d935-f69b-47e2-9da3-2e5f54f5e7f0")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, x := range fs {
		ids = append(ids, x.ID)
	}
	if strings.Join(ids, ",") != "a,b,c" {
		t.Errorf("ids = %v, want a, b, c", ids)
	}
	if got := f.calls[0].Query; got != "scan_id=0f81d935-f69b-47e2-9da3-2e5f54f5e7f0" {
		t.Errorf("query = %q", got)
	}
}

// A prefix that starts several scans: Vora names them.
func TestAmbiguousPrefix(t *testing.T) {
	get := "GET /orgs/acme/workspaces/produccion/scans/a1b2c3d4"
	tr, _ := tenant(t, map[string][]*answer{get: {{status: http.StatusConflict, body: `{"error":{"code":"ambiguous","message":"That id starts more than one record. Give more of it.","matches":["a1b2c3d4-1111-4111-8111-111111111111","a1b2c3d4-2222-4222-8222-222222222222"]}}`}}})
	_, _, err := tr.Scan(context.Background(), "a1b2c3d4")
	var e *Error
	if !errors.As(err, &e) || !errors.Is(err, ErrAmbiguous) || len(e.Matches) != 2 || e.Matches[1] != "a1b2c3d4-2222-4222-8222-222222222222" {
		t.Fatalf("err = %+v, %v", e, err)
	}
}
