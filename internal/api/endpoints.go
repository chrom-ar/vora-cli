package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// Seg escapes one path segment: a slug, an id.
func Seg(s string) string { return url.PathEscape(s) }

// OrgPath is /orgs/:org.
func OrgPath(org string) string { return "/orgs/" + Seg(org) }

// WorkspacePath is /orgs/:org/workspaces/:ws.
func WorkspacePath(org, workspace string) string {
	return OrgPath(org) + "/workspaces/" + Seg(workspace)
}

// Me is GET /me.
func (c *Client) Me(ctx context.Context) (*Me, []byte, error) {
	var me Me
	raw, err := c.Get(ctx, "/me", nil, &me)
	if err != nil {
		return nil, nil, err
	}
	return &me, raw, nil
}

// RevokeToken is DELETE /me/token: the token making the call.
func (c *Client) RevokeToken(ctx context.Context) error {
	_, err := c.Send(ctx, http.MethodDelete, "/me/token", nil, nil, nil)
	return err
}

// Orgs is GET /orgs: the person's organizations.
func (c *Client) Orgs(ctx context.Context) ([]Organization, []byte, error) {
	return entire[Organization](ctx, c, "/orgs")
}

// Org is GET /orgs/:org.
func (c *Client) Org(ctx context.Context, org string) (*Organization, []byte, error) {
	var o Organization
	raw, err := c.Get(ctx, OrgPath(org), nil, &o)
	if err != nil {
		return nil, nil, err
	}
	return &o, raw, nil
}

// Workspaces is GET /orgs/:org/workspaces: those the person is a member
// of.
func (c *Client) Workspaces(ctx context.Context, org string) ([]Workspace, []byte, error) {
	return entire[Workspace](ctx, c, OrgPath(org)+"/workspaces")
}

// Workspace is GET /orgs/:org/workspaces/:ws.
func (c *Client) Workspace(ctx context.Context, org, workspace string) (*Workspace, []byte, error) {
	var w Workspace
	raw, err := c.Get(ctx, WorkspacePath(org, workspace), nil, &w)
	if err != nil {
		return nil, nil, err
	}
	return &w, raw, nil
}

// entire fetches a list Vora doesn't page, with Vora's answer as is. A
// next page is an error: this vora would show only the first.
func entire[T any](ctx context.Context, c *Client, path string) ([]T, []byte, error) {
	var page struct {
		Data       []json.RawMessage `json:"data"`
		NextCursor *string           `json:"next_cursor"`
	}
	raw, err := c.Get(ctx, path, nil, &page)
	if err != nil {
		return nil, nil, err
	}
	if page.NextCursor != nil && *page.NextCursor != "" {
		return nil, nil, &Error{Status: http.StatusOK, Code: "http_error",
			Message: fmt.Sprintf("Vora's %s has more pages than this vora shows; upgrade vora", path)}
	}
	items := make([]T, 0, len(page.Data))
	for _, it := range page.Data {
		var v T
		if err := json.Unmarshal(it, &v); err != nil {
			return nil, nil, &Error{Status: http.StatusOK, Code: "http_error",
				Message: fmt.Sprintf("Vora's %s list isn't the JSON expected (%v)", path, err)}
		}
		items = append(items, v)
	}
	return items, raw, nil
}
