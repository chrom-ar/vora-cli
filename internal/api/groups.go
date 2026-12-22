package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
)

// Group gathers findings that share one cause, to decide them together.
type Group struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Note         string `json:"note"`
	Findings     int    `json:"findings"`
	Open         int    `json:"open"`
	Repositories int    `json:"repositories"`
	InsertedAt   string `json:"inserted_at"`
	WebURL       string `json:"web_url"`

	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes a group and keeps its JSON in Raw.
func (g *Group) UnmarshalJSON(b []byte) error {
	type plain Group
	if err := json.Unmarshal(b, (*plain)(g)); err != nil {
		return err
	}
	g.Raw = slices.Clone(b)
	return nil
}

// Suggestion is a set of open findings outside any group that look like
// one cause.
type Suggestion struct {
	Key          string `json:"key"`
	Category     string `json:"category"`
	Title        string `json:"title"`
	Findings     int    `json:"findings"`
	Repositories int    `json:"repositories"`
	GroupID      string `json:"group_id"` // The group already made from that cause.
}

// Groups is GET /groups: every group, by name.
func (t *Tenant) Groups(ctx context.Context) ([]Group, []byte, error) {
	return data[Group](ctx, t, "/groups")
}

// Suggestions is GET /groups/suggestions, the largest first.
func (t *Tenant) Suggestions(ctx context.Context) ([]Suggestion, []byte, error) {
	return data[Suggestion](ctx, t, "/groups/suggestions")
}

// CreateGroup is POST /groups; with a suggestion Vora may answer the group
// already made from it.
func (t *Tenant) CreateGroup(ctx context.Context, body map[string]any) (*Group, []byte, error) {
	return t.group(ctx, http.MethodPost, "/groups", body)
}

// UpdateGroup is PATCH /groups/<id> with any of name and note.
func (t *Tenant) UpdateGroup(ctx context.Context, id string, body map[string]any) (*Group, []byte, error) {
	return t.group(ctx, http.MethodPatch, "/groups/"+Seg(id), body)
}

func (t *Tenant) group(ctx context.Context, method, suffix string, body map[string]any) (*Group, []byte, error) {
	var g Group
	raw, err := t.Client.Send(ctx, method, t.Path(suffix), nil, body, &g)
	if err != nil {
		return nil, nil, err
	}
	return &g, raw, nil
}

// DeleteGroup is DELETE /groups/<id>: its findings stay, in no group.
func (t *Tenant) DeleteGroup(ctx context.Context, id string) error {
	_, err := t.Client.Send(ctx, http.MethodDelete, t.Path("/groups/"+Seg(id)), nil, nil, nil)
	return err
}

// AddToGroup is POST /groups/<id>/findings: how many findings changed.
func (t *Tenant) AddToGroup(ctx context.Context, id string, findingIDs []string) (int, []byte, error) {
	return t.members(ctx, http.MethodPost, id, findingIDs)
}

// RemoveFromGroup is DELETE /groups/<id>/findings.
func (t *Tenant) RemoveFromGroup(ctx context.Context, id string, findingIDs []string) (int, []byte, error) {
	return t.members(ctx, http.MethodDelete, id, findingIDs)
}

func (t *Tenant) members(ctx context.Context, method, id string, findingIDs []string) (int, []byte, error) {
	var out struct {
		Changed int `json:"changed"`
	}
	raw, err := t.Client.Send(ctx, method, t.Path("/groups/"+Seg(id)+"/findings"), nil, map[string]any{"finding_ids": findingIDs}, &out)
	if err != nil {
		return 0, nil, err
	}
	return out.Changed, raw, nil
}

// data is a list Vora answers whole: the items under "data".
func data[T any](ctx context.Context, t *Tenant, suffix string) ([]T, []byte, error) {
	var out struct {
		Data []T `json:"data"`
	}
	raw, err := t.Client.Get(ctx, t.Path(suffix), nil, &out)
	if err != nil {
		return nil, nil, err
	}
	return out.Data, raw, nil
}
