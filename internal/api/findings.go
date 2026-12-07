package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
)

// Finding is one finding as a list shows it; read on its own it also
// carries its prose.
type Finding struct {
	ID              string `json:"id"`
	ScanID          string `json:"scan_id"`
	FirstSeenScanID string `json:"first_seen_scan_id"`
	LastSeenScanID  string `json:"last_seen_scan_id"`
	RepositoryID    string `json:"repository_id"`
	Repository      struct {
		ID       string `json:"id"`
		FullName string `json:"full_name"`
	} `json:"repository"`
	TargetKind string `json:"target_kind"`
	Ref        string `json:"ref"`
	// Scope is "" for the repository's findings, else branch:<name> or
	// commit:<sha>: found by a requested scan, kept apart.
	Scope            string `json:"scope"`
	HeadSHA          string `json:"head_sha"`
	Severity         string `json:"severity"`
	Category         string `json:"category"`
	Title            string `json:"title"`
	FilePath         string `json:"file_path"`
	LineStart        int    `json:"line_start"`
	LineEnd          int    `json:"line_end"`
	Status           string `json:"status"`
	StatusReason     string `json:"status_reason"`
	StatusReasonCode string `json:"status_reason_code"`
	StatusChangedAt  string `json:"status_changed_at"`
	InsertedAt       string `json:"inserted_at"`
	WebURL           string `json:"web_url"`

	CWE                string          `json:"cwe"`
	Explanation        string          `json:"explanation"`
	Suggestion         string          `json:"suggestion"`
	RemediationTests   []string        `json:"remediation_tests"`
	PreventiveControls []string        `json:"preventive_controls"`
	Evidence           json.RawMessage `json:"evidence"`
	Detail             *FindingDetail  `json:"detail"`

	Raw json.RawMessage `json:"-"` // The finding as Vora sent it.
}

// UnmarshalJSON decodes a finding and keeps its JSON in Raw.
func (f *Finding) UnmarshalJSON(b []byte) error {
	type plain Finding
	if err := json.Unmarshal(b, (*plain)(f)); err != nil {
		return err
	}
	f.Raw = slices.Clone(b)
	return nil
}

// ScanFindings is every finding of a scan, oldest first.
func (t *Tenant) ScanFindings(ctx context.Context, scanID string) ([]Finding, error) {
	p, err := t.Findings(ctx, Query{"scan_id": {scanID}}, true)
	if err != nil {
		return nil, err
	}
	slices.Reverse(p.Items)
	return p.Items, nil
}

// Location is the finding's place in the code: path:start, or
// path:start-end.
func (f *Finding) Location() string {
	switch {
	case f.LineStart == 0:
		return f.FilePath
	case f.LineEnd > f.LineStart:
		return fmt.Sprintf("%s:%d-%d", f.FilePath, f.LineStart, f.LineEnd)
	}
	return fmt.Sprintf("%s:%d", f.FilePath, f.LineStart)
}

// FindingDetail is a private scan's prose, opened.
type FindingDetail struct {
	Explanation        string          `json:"explanation"`
	Suggestion         string          `json:"suggestion"`
	RemediationTests   []string        `json:"remediation_tests"`
	PreventiveControls []string        `json:"preventive_controls"`
	Evidence           json.RawMessage `json:"evidence"`
}

// Prose is the finding's prose to show: its opened detail when it has
// one, else its own.
func (f *Finding) Prose() (explanation, suggestion string, tests, controls []string, evidence json.RawMessage) {
	if d := f.Detail; d != nil {
		return d.Explanation, d.Suggestion, d.RemediationTests, d.PreventiveControls, d.Evidence
	}
	return f.Explanation, f.Suggestion, f.RemediationTests, f.PreventiveControls, f.Evidence
}

// Findings is GET /findings.
func (t *Tenant) Findings(ctx context.Context, q Query, all bool) (*Page[Finding], error) {
	return List[Finding](ctx, t.Client, t.Path("/findings"), q, all)
}

// Finding is GET /findings/<id>.
func (t *Tenant) Finding(ctx context.Context, id string) (*Finding, []byte, error) {
	var f Finding
	raw, err := t.Client.Get(ctx, t.Path("/findings/"+Seg(id)), nil, &f)
	if err != nil {
		return nil, nil, err
	}
	return &f, raw, nil
}

// DismissFinding is POST /findings/<id>/dismiss: the finding becomes
// dismissed, with the reason and one of the six reason codes.
func (t *Tenant) DismissFinding(ctx context.Context, id, reason, code string) (*Finding, []byte, error) {
	var f Finding
	raw, err := t.Client.Send(ctx, http.MethodPost, t.Path("/findings/"+Seg(id)+"/dismiss"), nil,
		map[string]string{"reason": reason, "reason_code": code}, &f)
	if err != nil {
		return nil, nil, err
	}
	return &f, raw, nil
}

// AcceptFinding is POST /findings/<id>/accept: the finding becomes
// acknowledged, with the reason.
func (t *Tenant) AcceptFinding(ctx context.Context, id, reason string) (*Finding, []byte, error) {
	var f Finding
	raw, err := t.Client.Send(ctx, http.MethodPost, t.Path("/findings/"+Seg(id)+"/accept"), nil,
		map[string]string{"reason": reason}, &f)
	if err != nil {
		return nil, nil, err
	}
	return &f, raw, nil
}

// ReopenFinding is POST /findings/<id>/reopen: the finding becomes open.
func (t *Tenant) ReopenFinding(ctx context.Context, id string) (*Finding, []byte, error) {
	var f Finding
	raw, err := t.Client.Send(ctx, http.MethodPost, t.Path("/findings/"+Seg(id)+"/reopen"), nil,
		map[string]string{}, &f)
	if err != nil {
		return nil, nil, err
	}
	return &f, raw, nil
}
