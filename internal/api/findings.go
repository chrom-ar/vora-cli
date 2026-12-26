package api

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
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
	StatusActor      *Named `json:"status_actor"` // The person who made the last status change.
	StatusToken      *Named `json:"status_token"` // The service token that did instead.
	InsertedAt       string `json:"inserted_at"`
	UpdatedAt        string `json:"updated_at"`

	Fingerprint string       `json:"fingerprint"` // The same problem across rows.
	PullRequest *PullRequest `json:"pull_request"`
	Profiles    []ProfileRef `json:"profiles"`
	Proposal    *Proposal    `json:"proposal"` // A reply's decision waiting for a person.

	Group    *Named `json:"group"`
	Owner    *Named `json:"owner"`     // Who answers for an accepted risk.
	ReviewAt string `json:"review_at"` // The date it's decided again.
	// EarlierFindingID is a finding already decided in the same place: the
	// code changed since, so that decision doesn't cover this one.
	EarlierFindingID string        `json:"earlier_finding_id"`
	MovedTo          string        `json:"moved_to"` // Where the flagged code went.
	SeverityRule     *SeverityFrom `json:"severity_rule"`
	Manipulation     *Manipulation `json:"manipulation"`

	CredentialCheck *CredentialCheck `json:"credential_check"` // nil: never asked.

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
	Context            *FindingContext `json:"context"`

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

// Named is a person, a token or a group beside a finding. A person's Name
// may be empty; Vora never gives their email.
type Named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Label is its name, else its id, else "" for nil.
func (n *Named) Label() string {
	if n == nil {
		return ""
	}
	return cmp.Or(n.Name, n.ID)
}

// SeverityFrom is the profile whose rule set a finding's severity, and
// what the reviewers had reported.
type SeverityFrom struct {
	ProfileID string `json:"profile_id"`
	Reported  string `json:"reported"`
}

// Manipulation says whether Vora found the quoted instruction in the file.
type Manipulation struct {
	Located bool `json:"located"`
}

// FindingContext is what the scan that last saw a finding was told.
type FindingContext struct {
	Applied bool `json:"applied"`
	Layers  []struct {
		Source    string `json:"source"`
		Path      string `json:"path"`
		Truncated bool   `json:"truncated"`
		Error     string `json:"error"`
	} `json:"layers"`
	ReliedOn *struct {
		Source string `json:"source"`
		Effect string `json:"effect"` // explained or lowered
		Quote  string `json:"quote"`
	} `json:"relied_on"`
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

// Review is when an accepted risk is decided again and who answers for
// it: a person's id or email. Vora fills in what is left empty.
type Review struct {
	At, Owner string
}

func (r Review) addTo(body map[string]any) {
	if r.At != "" {
		body["review_at"] = r.At
	}
	switch {
	case strings.Contains(r.Owner, "@"):
		body["owner_email"] = r.Owner
	case r.Owner != "":
		body["owner_id"] = r.Owner
	}
}

// Dismissal is why a finding is dismissed: a reason and one of the six
// reason codes. With Rule, Vora also writes the rule that keeps it so.
type Dismissal struct {
	Reason, Code string
	Rule         bool
	Review       Review // With the code accepted_risk.
}

// DismissFinding is POST /findings/<id>/dismiss: the finding becomes
// dismissed.
func (t *Tenant) DismissFinding(ctx context.Context, id string, d Dismissal) (*Dismissed, []byte, error) {
	body := map[string]any{"reason": d.Reason, "reason_code": d.Code}
	if d.Rule {
		body["rule"] = true
	}
	d.Review.addTo(body)
	var out Dismissed
	raw, err := t.Client.Send(ctx, http.MethodPost, t.Path("/findings/"+Seg(id)+"/dismiss"), nil, body, &out)
	if err != nil {
		return nil, nil, err
	}
	return &out, raw, nil
}

// ResolveFinding is POST /findings/<id>/resolve: the finding is confirmed
// fixed; Vora gives a reason when reason is empty. A code, for a
// credentials finding, says what happened to the secret: rotated or
// removed_only.
func (t *Tenant) ResolveFinding(ctx context.Context, id, reason, code string) (*Finding, []byte, error) {
	body := map[string]any{}
	if reason != "" {
		body["reason"] = reason
	}
	if code != "" {
		body["reason_code"] = code
	}
	return t.changeFinding(ctx, id, "resolve", body)
}

// Acceptance is why a finding's risk is accepted and, with a Condition,
// while what holds, checked also on the repositories RepoIDs names.
type Acceptance struct {
	Reason, Condition string
	RepoIDs           []string
	Review            Review
}

// AcceptFinding is POST /findings/<id>/accept: the finding becomes
// acknowledged, or conditional.
func (t *Tenant) AcceptFinding(ctx context.Context, id string, a Acceptance) (*Finding, []byte, error) {
	body := map[string]any{"reason": a.Reason}
	if a.Condition != "" {
		body["condition"] = a.Condition
	}
	if len(a.RepoIDs) > 0 {
		body["repository_ids"] = a.RepoIDs
	}
	a.Review.addTo(body)
	return t.changeFinding(ctx, id, "accept", body)
}

// ReopenFinding is POST /findings/<id>/reopen: the finding becomes open.
func (t *Tenant) ReopenFinding(ctx context.Context, id string) (*Finding, []byte, error) {
	return t.changeFinding(ctx, id, "reopen", nil)
}

func (t *Tenant) changeFinding(ctx context.Context, id, action string, body map[string]any) (*Finding, []byte, error) {
	if body == nil {
		body = map[string]any{}
	}
	var f Finding
	raw, err := t.Client.Send(ctx, http.MethodPost, t.Path("/findings/"+Seg(id)+"/"+action), nil, body, &f)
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
