package api

import (
	"context"
	"net/http"
)

// WorkspaceContext is what the reviewers are told for every repository,
// and the files read from each one's default branch.
type WorkspaceContext struct {
	Context *string  `json:"context"`
	Paths   []string `json:"paths"`
}

// RepoContext is a repository's own context, whether it takes the
// workspace's too, and what its latest scan used.
type RepoContext struct {
	Context  *string        `json:"context"`
	Inherit  bool           `json:"inherit"`
	LastUsed *ContextRecord `json:"last_used"`
}

// ContextRecord is what a scan was told: the layers, never the text.
type ContextRecord struct {
	Applied   bool           `json:"applied"`
	Dismissed int            `json:"dismissed"`
	Layers    []ContextLayer `json:"layers"`
}

// ContextLayer is one source of a scan's context.
type ContextLayer struct {
	Source      string `json:"source"` // workspace, file or repository
	Path        string `json:"path"`
	Commit      string `json:"commit"`
	Fingerprint string `json:"fingerprint"`
	Error       string `json:"error"` // unavailable, unreadable or too_large
	Truncated   bool   `json:"truncated"`
}

// Context is GET /context.
func (t *Tenant) Context(ctx context.Context) (*WorkspaceContext, []byte, error) {
	var c WorkspaceContext
	raw, err := t.Client.Get(ctx, t.Path("/context"), nil, &c)
	if err != nil {
		return nil, nil, err
	}
	return &c, raw, nil
}

// SetContext is PUT /context with any of context and paths.
func (t *Tenant) SetContext(ctx context.Context, body map[string]any) (*WorkspaceContext, []byte, error) {
	var c WorkspaceContext
	raw, err := t.Client.Send(ctx, http.MethodPut, t.Path("/context"), nil, body, &c)
	if err != nil {
		return nil, nil, err
	}
	return &c, raw, nil
}

// RepoContext is GET /repositories/<id>/context.
func (t *Tenant) RepoContext(ctx context.Context, repoID string) (*RepoContext, []byte, error) {
	return t.repoContext(ctx, http.MethodGet, repoID, nil)
}

// SetRepoContext is PUT /repositories/<id>/context with any of context
// and inherit.
func (t *Tenant) SetRepoContext(ctx context.Context, repoID string, body map[string]any) (*RepoContext, []byte, error) {
	return t.repoContext(ctx, http.MethodPut, repoID, body)
}

func (t *Tenant) repoContext(ctx context.Context, method, repoID string, body map[string]any) (*RepoContext, []byte, error) {
	var c RepoContext
	var b any
	if body != nil {
		b = body
	}
	raw, err := t.Client.Send(ctx, method, t.Path("/repositories/"+Seg(repoID)+"/context"), nil, b, &c)
	if err != nil {
		return nil, nil, err
	}
	return &c, raw, nil
}
