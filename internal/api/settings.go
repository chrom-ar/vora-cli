package api

import (
	"context"
	"net/http"
)

// AcceptancePolicy is how many days a risk may stay accepted: nil is no
// limit.
type AcceptancePolicy struct {
	MaxDays *int `json:"max_days"`
}

// Sweep is whether Vora rechecks the open findings every week.
type Sweep struct {
	Enabled bool `json:"enabled"`
}

// ReplyTrust is whether replies in merge request threads change findings
// without a person applying them, and whose are ignored.
type ReplyTrust struct {
	Trusted        bool     `json:"trusted"`
	IgnoredAuthors []string `json:"ignored_authors"`
}

// RepoReplyTrust is a repository's own ReplyTrust, nil when it follows the
// workspace, and what applies to it.
type RepoReplyTrust struct {
	Trusted   *bool `json:"trusted"`
	Effective bool  `json:"effective"`
}

// Outsiders is whether pull requests from outside the project wait for
// approval in public repositories.
type Outsiders struct {
	Ask bool `json:"ask"`
}

// RepoOutsiders is a repository's own Outsiders, nil when it follows the
// workspace, and what applies to it.
type RepoOutsiders struct {
	Ask       *bool `json:"ask"`
	Effective bool  `json:"effective"`
}

// AcceptancePolicy is GET /acceptance-policy.
func (t *Tenant) AcceptancePolicy(ctx context.Context) (*AcceptancePolicy, []byte, error) {
	return setting[AcceptancePolicy](ctx, t, http.MethodGet, "/acceptance-policy", nil)
}

// SetAcceptancePolicy is PUT /acceptance-policy; nil is no limit.
func (t *Tenant) SetAcceptancePolicy(ctx context.Context, maxDays *int) (*AcceptancePolicy, []byte, error) {
	return setting[AcceptancePolicy](ctx, t, http.MethodPut, "/acceptance-policy", map[string]any{"max_days": maxDays})
}

// Sweep is GET /sweep.
func (t *Tenant) Sweep(ctx context.Context) (*Sweep, []byte, error) {
	return setting[Sweep](ctx, t, http.MethodGet, "/sweep", nil)
}

// SetSweep is PUT /sweep.
func (t *Tenant) SetSweep(ctx context.Context, enabled bool) (*Sweep, []byte, error) {
	return setting[Sweep](ctx, t, http.MethodPut, "/sweep", map[string]any{"enabled": enabled})
}

// ReplyTrust is GET /reply-trust.
func (t *Tenant) ReplyTrust(ctx context.Context) (*ReplyTrust, []byte, error) {
	return setting[ReplyTrust](ctx, t, http.MethodGet, "/reply-trust", nil)
}

// SetReplyTrust is PUT /reply-trust with any of trusted and
// ignored_authors.
func (t *Tenant) SetReplyTrust(ctx context.Context, body map[string]any) (*ReplyTrust, []byte, error) {
	return setting[ReplyTrust](ctx, t, http.MethodPut, "/reply-trust", body)
}

// RepoReplyTrust is GET /repositories/<id>/reply-trust.
func (t *Tenant) RepoReplyTrust(ctx context.Context, id string) (*RepoReplyTrust, []byte, error) {
	return setting[RepoReplyTrust](ctx, t, http.MethodGet, "/repositories/"+Seg(id)+"/reply-trust", nil)
}

// SetRepoReplyTrust is PUT /repositories/<id>/reply-trust; nil follows the
// workspace.
func (t *Tenant) SetRepoReplyTrust(ctx context.Context, id string, trusted *bool) (*RepoReplyTrust, []byte, error) {
	return setting[RepoReplyTrust](ctx, t, http.MethodPut, "/repositories/"+Seg(id)+"/reply-trust", map[string]any{"trusted": trusted})
}

// Outsiders is GET /outsiders.
func (t *Tenant) Outsiders(ctx context.Context) (*Outsiders, []byte, error) {
	return setting[Outsiders](ctx, t, http.MethodGet, "/outsiders", nil)
}

// SetOutsiders is PUT /outsiders; false scans what was waiting.
func (t *Tenant) SetOutsiders(ctx context.Context, ask bool) (*Outsiders, []byte, error) {
	return setting[Outsiders](ctx, t, http.MethodPut, "/outsiders", map[string]any{"ask": ask})
}

// RepoOutsiders is GET /repositories/<id>/outsiders.
func (t *Tenant) RepoOutsiders(ctx context.Context, id string) (*RepoOutsiders, []byte, error) {
	return setting[RepoOutsiders](ctx, t, http.MethodGet, "/repositories/"+Seg(id)+"/outsiders", nil)
}

// SetRepoOutsiders is PUT /repositories/<id>/outsiders; nil follows the
// workspace.
func (t *Tenant) SetRepoOutsiders(ctx context.Context, id string, ask *bool) (*RepoOutsiders, []byte, error) {
	return setting[RepoOutsiders](ctx, t, http.MethodPut, "/repositories/"+Seg(id)+"/outsiders", map[string]any{"ask": ask})
}

// Links is GET /repositories/<id>/links: the repositories whose default
// branches the conditions accepted on this one's findings are also checked
// against.
func (t *Tenant) Links(ctx context.Context, id string) ([]Repository, []byte, error) {
	return t.links(ctx, http.MethodGet, id, nil)
}

// SetLinks is PUT /repositories/<id>/links: exactly these repositories.
func (t *Tenant) SetLinks(ctx context.Context, id string, ids []string) ([]Repository, []byte, error) {
	return t.links(ctx, http.MethodPut, id, map[string]any{"linked": ids})
}

func (t *Tenant) links(ctx context.Context, method, id string, body map[string]any) ([]Repository, []byte, error) {
	l, raw, err := setting[struct {
		Linked []Repository `json:"linked"`
	}](ctx, t, method, "/repositories/"+Seg(id)+"/links", body)
	if err != nil {
		return nil, nil, err
	}
	return l.Linked, raw, nil
}

func setting[T any](ctx context.Context, t *Tenant, method, suffix string, body map[string]any) (*T, []byte, error) {
	var payload any
	if body != nil {
		payload = body
	}
	var out T
	raw, err := t.Client.Send(ctx, method, t.Path(suffix), nil, payload, &out)
	if err != nil {
		return nil, nil, err
	}
	return &out, raw, nil
}
