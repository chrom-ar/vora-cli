package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/chrom-ar/vora-cli/internal/api/apitest"
)

const fixedPath = "GET /orgs/acme/workspaces/produccion/findings/3f1c9a52/fixed"

func body(t *testing.T, fixture string) string {
	t.Helper()
	return string(apitest.Load(t, fixture).Response.Body)
}

func TestFixedSendsOneOfRefAndSHA(t *testing.T) {
	const sha = "5e6f7a8b9c0d1e2f3a4b5c6d7e8f90a1b2c3d4e5"
	present := body(t, "findings.fixed.present")
	tr, f := tenant(t, map[string][]*answer{fixedPath: {{status: http.StatusOK, body: present}, {status: http.StatusOK, body: present}}})
	if _, err := tr.Fixed(context.Background(), "3f1c9a52", "fix/x", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Fixed(context.Background(), "3f1c9a52", "", sha); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[0].Query; got != "ref=fix%2Fx" {
		t.Errorf("query = %q", got)
	}
	if got := f.calls[1].Query; got != "sha="+sha {
		t.Errorf("query = %q", got)
	}
}

func TestFixedDecodes(t *testing.T) {
	present := body(t, "findings.fixed.present")
	tr, _ := tenant(t, map[string][]*answer{fixedPath: {{status: http.StatusOK, body: present}}})
	fx, err := tr.Fixed(context.Background(), "3f1c9a52", "feat/export", "")
	if err != nil {
		t.Fatal(err)
	}
	if fx.Verdict != "present" || fx.Match == nil || fx.Match.ID == "" || fx.Scan == nil || fx.Scan.HeadSHA == "" || fx.Finding.ID == "" || string(fx.Raw) != present {
		t.Errorf("fixed = %+v", fx)
	}
}

func TestCompareDecodes(t *testing.T) {
	ok := body(t, "scans.compare.ok")
	tr, _ := tenant(t, map[string][]*answer{"GET /orgs/acme/workspaces/produccion/scans/b7a1c0de/compare": {{status: http.StatusOK, body: ok}}})
	c, err := tr.Compare(context.Background(), "b7a1c0de")
	if err != nil {
		t.Fatal(err)
	}
	if c.Counts.Fixed != len(c.Fixed) || c.Counts.New != len(c.New) || c.Counts.Remaining != len(c.Remaining) || c.Scan.ID == "" || string(c.Raw) != ok {
		t.Errorf("compare = %+v", c)
	}
	if len(c.Remaining) > 0 && (c.Remaining[0].Finding.ID == "" || c.Remaining[0].Match.ID == "") {
		t.Errorf("remaining = %+v", c.Remaining[0])
	}
}
