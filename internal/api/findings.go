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
	StatusActor      *Actor `json:"status_actor"` // Who made the last status change.
	InsertedAt       string `json:"inserted_at"`
	UpdatedAt        string `json:"updated_at"`

	Fingerprint string       `json:"fingerprint"` // The same problem across rows.
	PullRequest *PullRequest `json:"pull_request"`
	Profiles    []ProfileRef `json:"profiles"`
	Proposal    *Proposal    `json:"proposal"` // A reply's decision waiting for a person.

	Condition             *string         `json:"condition"` // What it was accepted on, when conditional.
	ConditionCheck        *ConditionCheck `json:"condition_check"`
	ConditionRepositories []Repository    `json:"condition_repositories"`
	WebURL                string          `json:"web_url"`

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

// Actor is a person as Vora shows them to others: no email.
type Actor struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Dismissed is a dismissed finding and, when one was asked for, the rule
// written with it.
type Dismissed struct {
	Finding
	Rule *Rule `json:"rule"`
}

// UnmarshalJSON decodes the finding and the rule beside it.
func (d *Dismissed) UnmarshalJSON(b []byte) error {
	var r struct {
		Rule *Rule `json:"rule"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	d.Rule = r.Rule
	return d.Finding.UnmarshalJSON(b)
}

// DismissFinding is POST /findings/<id>/dismiss: the finding becomes
// dismissed, with the reason and one of the six reason codes; with rule,
// Vora also writes the rule that keeps it so.
func (t *Tenant) DismissFinding(ctx context.Context, id, reason, code string, rule bool) (*Dismissed, []byte, error) {
	body := map[string]any{"reason": reason, "reason_code": code}
	if rule {
		body["rule"] = true
	}
	var d Dismissed
	raw, err := t.Client.Send(ctx, http.MethodPost, t.Path("/findings/"+Seg(id)+"/dismiss"), nil, body, &d)
	if err != nil {
		return nil, nil, err
	}
	return &d, raw, nil
}

// ResolveFinding is POST /findings/<id>/resolve: the finding is confirmed
// fixed; Vora gives a reason when reason is empty.
func (t *Tenant) ResolveFinding(ctx context.Context, id, reason string) (*Finding, []byte, error) {
	body := map[string]string{}
	if reason != "" {
		body["reason"] = reason
	}
	var f Finding
	raw, err := t.Client.Send(ctx, http.MethodPost, t.Path("/findings/"+Seg(id)+"/resolve"), nil, body, &f)
	if err != nil {
		return nil, nil, err
	}
	return &f, raw, nil
}

// AcceptFinding is POST /findings/<id>/accept: the finding becomes
// acknowledged, with the reason, or conditional while condition holds,
// checked also on the repositories repoIDs names.
func (t *Tenant) AcceptFinding(ctx context.Context, id, reason, condition string, repoIDs []string) (*Finding, []byte, error) {
	var f Finding
	body := map[string]any{"reason": reason}
	if condition != "" {
		body["condition"] = condition
	}
	if len(repoIDs) > 0 {
		body["repository_ids"] = repoIDs
	}
	raw, err := t.Client.Send(ctx, http.MethodPost, t.Path("/findings/"+Seg(id)+"/accept"), nil, body, &f)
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

// ConditionCheck is Vora's last check of an accepted condition.
type ConditionCheck struct {
	Verdict     string `json:"verdict"` // holds, broken, unknown or error
	Explanation string `json:"explanation"`
	Error       string `json:"error"`
	CheckedAt   string `json:"checked_at"`
}
