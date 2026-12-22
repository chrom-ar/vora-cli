package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
)

// Profile is a team's part of the workspace: what it owns and who is on it.
type Profile struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Scope         []ScopeEntry   `json:"scope"`
	Repositories  int            `json:"repositories"`
	Members       []Member       `json:"members"`
	Context       *string        `json:"context"`
	StatusGate    *string        `json:"status_gate"` // nil follows each repository.
	WebURL        string         `json:"web_url"`
	SeverityRules []SeverityRule `json:"severity_rules"`

	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes a profile and keeps its JSON in Raw.
func (p *Profile) UnmarshalJSON(b []byte) error {
	type plain Profile
	if err := json.Unmarshal(b, (*plain)(p)); err != nil {
		return err
	}
	p.Raw = slices.Clone(b)
	return nil
}

// ProfileRef names a profile, as a finding lists them.
type ProfileRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ScopeEntry is a repository pattern and, optionally, the paths in it;
// no paths is the whole repository.
type ScopeEntry struct {
	Repository string   `json:"repository"`
	Paths      []string `json:"paths"`
}

// SeverityRule sets the severity of a profile's findings of a category
// (or any), in some paths or, with none, anywhere.
type SeverityRule struct {
	Category string   `json:"category"`
	Paths    []string `json:"paths"`
	Severity string   `json:"severity"`

	raw json.RawMessage
}

// UnmarshalJSON decodes a rule and keeps its JSON, to send it back whole.
func (r *SeverityRule) UnmarshalJSON(b []byte) error {
	type plain SeverityRule
	if err := json.Unmarshal(b, (*plain)(r)); err != nil {
		return err
	}
	r.raw = slices.Clone(b)
	return nil
}

// MarshalJSON is the rule as Vora sent it, or a new one's fields.
func (r SeverityRule) MarshalJSON() ([]byte, error) {
	if r.raw != nil {
		return r.raw, nil
	}
	type plain SeverityRule
	return json.Marshal(plain(r))
}

// Member is someone on a profile.
type Member struct {
	UserID   string  `json:"user_id"`
	Email    string  `json:"email"`
	Name     *string `json:"name"`
	LastName *string `json:"last_name"`
	Lead     bool    `json:"lead"`
}

// Profiles is GET /profiles: every profile, by name.
func (t *Tenant) Profiles(ctx context.Context) ([]Profile, []byte, error) {
	var out struct {
		Data []Profile `json:"data"`
	}
	raw, err := t.Client.Get(ctx, t.Path("/profiles"), nil, &out)
	if err != nil {
		return nil, nil, err
	}
	return out.Data, raw, nil
}

// Profile is GET /profiles/<id>.
func (t *Tenant) Profile(ctx context.Context, id string) (*Profile, []byte, error) {
	return t.profile(ctx, http.MethodGet, "/profiles/"+Seg(id), nil)
}

// CreateProfile is POST /profiles.
func (t *Tenant) CreateProfile(ctx context.Context, body map[string]any) (*Profile, []byte, error) {
	return t.profile(ctx, http.MethodPost, "/profiles", body)
}

// UpdateProfile is PATCH /profiles/<id> with any of name, scope, context,
// status_gate, severity_rules.
func (t *Tenant) UpdateProfile(ctx context.Context, id string, body map[string]any) (*Profile, []byte, error) {
	return t.profile(ctx, http.MethodPatch, "/profiles/"+Seg(id), body)
}

// SetMembers is PUT /profiles/<id>/members: exactly these people.
func (t *Tenant) SetMembers(ctx context.Context, id string, members []map[string]any) (*Profile, []byte, error) {
	return t.profile(ctx, http.MethodPut, "/profiles/"+Seg(id)+"/members", map[string]any{"members": members})
}

func (t *Tenant) profile(ctx context.Context, method, suffix string, body map[string]any) (*Profile, []byte, error) {
	var p Profile
	var b any
	if body != nil {
		b = body
	}
	raw, err := t.Client.Send(ctx, method, t.Path(suffix), nil, b, &p)
	if err != nil {
		return nil, nil, err
	}
	return &p, raw, nil
}

// DeleteProfile is DELETE /profiles/<id>: its rules retire.
func (t *Tenant) DeleteProfile(ctx context.Context, id string) error {
	_, err := t.Client.Send(ctx, http.MethodDelete, t.Path("/profiles/"+Seg(id)), nil, nil, nil)
	return err
}

// ProfileMode is GET /profile-mode: strict or any.
func (t *Tenant) ProfileMode(ctx context.Context) (string, []byte, error) {
	return t.mode(ctx, http.MethodGet, nil)
}

// SetProfileMode is PUT /profile-mode.
func (t *Tenant) SetProfileMode(ctx context.Context, mode string) (string, []byte, error) {
	return t.mode(ctx, http.MethodPut, map[string]any{"mode": mode})
}

func (t *Tenant) mode(ctx context.Context, method string, body any) (string, []byte, error) {
	var out struct {
		Mode string `json:"mode"`
	}
	raw, err := t.Client.Send(ctx, method, t.Path("/profile-mode"), nil, body, &out)
	if err != nil {
		return "", nil, err
	}
	return out.Mode, raw, nil
}
