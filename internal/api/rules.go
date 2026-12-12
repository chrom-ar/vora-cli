package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
)

// Rule tells Vora something in the code is on purpose. A rule with no
// Repository is the workspace's.
type Rule struct {
	ID               string        `json:"id"`
	Kind             string        `json:"kind"` // prose, file_glob or exact_anchor
	Status           string        `json:"status"`
	Repository       *Repository   `json:"repository"`
	ProfileID        string        `json:"profile_id"`
	Preview          *PreviewState `json:"preview"`
	Statement        string        `json:"statement"`
	Category         string        `json:"category"`
	FileGlob         string        `json:"file_glob"`
	FilePath         string        `json:"file_path"`
	LineStart        *int          `json:"line_start"`
	LineEnd          *int          `json:"line_end"`
	Reason           string        `json:"reason"`
	ProposedBy       string        `json:"proposed_by"`
	Version          int           `json:"version"`
	SupersedesRuleID string        `json:"supersedes_rule_id"`
	ActivatedAt      string        `json:"activated_at"`
	RetiredAt        string        `json:"retired_at"`
	RetiredReason    string        `json:"retired_reason"`
	ResolvedCount    int           `json:"resolved_count"`
	ExcludedIn       []Repository  `json:"excluded_in"`
	InsertedAt       string        `json:"inserted_at"`
	WebURL           string        `json:"web_url"`

	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes a rule and keeps its JSON in Raw.
func (r *Rule) UnmarshalJSON(b []byte) error {
	type plain Rule
	if err := json.Unmarshal(b, (*plain)(r)); err != nil {
		return err
	}
	r.Raw = slices.Clone(b)
	return nil
}

// Text is what the rule says in a line: its statement, its glob, or the
// place it anchors, with its category.
func (r *Rule) Text() string {
	switch r.Kind {
	case "file_glob":
		return r.FileGlob
	case "exact_anchor":
		s := r.FilePath
		if r.LineStart != nil {
			s += fmt.Sprintf(":%d", *r.LineStart)
			if r.LineEnd != nil && *r.LineEnd != *r.LineStart {
				s += fmt.Sprintf("-%d", *r.LineEnd)
			}
		}
		if r.Category != "" {
			s += " (" + r.Category + ")"
		}
		return s
	default:
		return r.Statement
	}
}

// Rules is GET /rules: a page of rules, or every page with all.
func (t *Tenant) Rules(ctx context.Context, q Query, all bool) (*Page[Rule], error) {
	return List[Rule](ctx, t.Client, t.Path("/rules"), q, all)
}

// Rule is GET /rules/<id>; id may be a prefix.
func (t *Tenant) Rule(ctx context.Context, id string) (*Rule, []byte, error) {
	return t.rule(ctx, http.MethodGet, "/rules/"+Seg(id), nil)
}

// CreateRule is POST /rules with the rule's fields.
func (t *Tenant) CreateRule(ctx context.Context, body map[string]any) (*Rule, []byte, error) {
	return t.rule(ctx, http.MethodPost, "/rules", body)
}

// UpdateRule is PATCH /rules/<id>: a nil value clears that field. The
// answer is the rule in force, whose id differs when Vora replaced it.
func (t *Tenant) UpdateRule(ctx context.Context, id string, body map[string]any) (*Rule, []byte, error) {
	return t.rule(ctx, http.MethodPatch, "/rules/"+Seg(id), body)
}

// RetireRule is POST /rules/<id>/retire: what it resolved reopens.
func (t *Tenant) RetireRule(ctx context.Context, id, reason string) (*Rule, []byte, error) {
	return t.rule(ctx, http.MethodPost, "/rules/"+Seg(id)+"/retire", map[string]any{"reason": reason})
}

// ActivateRule is POST /rules/<id>/activate, for a rule Vora proposed.
func (t *Tenant) ActivateRule(ctx context.Context, id string) (*Rule, []byte, error) {
	return t.rule(ctx, http.MethodPost, "/rules/"+Seg(id)+"/activate", map[string]any{})
}

// ExcludeRule is POST /rules/<id>/exclude: a workspace rule, switched off
// in one repository.
func (t *Tenant) ExcludeRule(ctx context.Context, id, repoID, reason string) (*Rule, []byte, error) {
	body := map[string]any{"repository_id": repoID}
	if reason != "" {
		body["reason"] = reason
	}
	return t.rule(ctx, http.MethodPost, "/rules/"+Seg(id)+"/exclude", body)
}

// IncludeRule is POST /rules/<id>/include: a workspace rule, switched
// back on in one repository.
func (t *Tenant) IncludeRule(ctx context.Context, id, repoID string) (*Rule, []byte, error) {
	return t.rule(ctx, http.MethodPost, "/rules/"+Seg(id)+"/include", map[string]any{"repository_id": repoID})
}

func (t *Tenant) rule(ctx context.Context, method, suffix string, body map[string]any) (*Rule, []byte, error) {
	var r Rule
	var b any
	if body != nil {
		b = body
	}
	raw, err := t.Client.Send(ctx, method, t.Path(suffix), nil, b, &r)
	if err != nil {
		return nil, nil, err
	}
	return &r, raw, nil
}

// PreviewState is a rule's preview as the rule carries it.
type PreviewState struct {
	State   string `json:"state"` // running, done or failed
	Current bool   `json:"current"`
}

// RulePreview is a rule judged against the open findings it would reach,
// resolving none.
type RulePreview struct {
	State          string  `json:"state"`   // running, done or failed
	Current        bool    `json:"current"` // true only on a done run of the present wording.
	Evaluated      int     `json:"evaluated"`
	PrivateSkipped int     `json:"private_skipped"`
	Resolves       int     `json:"resolves"`
	NearMisses     int     `json:"near_misses"`
	FinishedAt     *string `json:"finished_at"`
}

// Over is whether the preview is done or failed.
func (p *RulePreview) Over() bool { return p.State == "done" || p.State == "failed" }

// Settled is whether the present wording's preview ended. Current is
// true only on a done run of the present wording; a failed run reads
// false, and is always the present wording's (an edit starts a new run).
func (p *RulePreview) Settled() bool { return p.State == "failed" || p.State == "done" && p.Current }

// Earlier is a done run of an earlier wording, while the new one runs.
func (p *RulePreview) Earlier() bool { return p.State == "done" && !p.Current }

// RulePreview is GET /rules/<id>/preview.
func (t *Tenant) RulePreview(ctx context.Context, id string) (*RulePreview, []byte, error) {
	var p RulePreview
	raw, err := t.Client.Get(ctx, t.Path("/rules/"+Seg(id)+"/preview"), nil, &p)
	if err != nil {
		return nil, nil, err
	}
	return &p, raw, nil
}
