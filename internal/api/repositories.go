package api

import "context"

// Repository is one of the workspace's repositories, as the API names it.
type Repository struct {
	ID            string `json:"id"`
	Provider      string `json:"provider"`
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	Status        string `json:"status"`
	WebURL        string `json:"web_url"`
}

// Tenant is one organization's workspace on a Client: where its
// repositories, scans and findings are.
type Tenant struct {
	Client    *Client
	Org       string
	Workspace string
}

// In is the Tenant for an organization's workspace of this Client.
func (c *Client) In(org, workspace string) *Tenant {
	return &Tenant{Client: c, Org: org, Workspace: workspace}
}

// Path is the workspace's API path with suffix added.
func (t *Tenant) Path(suffix string) string { return WorkspacePath(t.Org, t.Workspace) + suffix }

// Repositories is GET /repositories.
func (t *Tenant) Repositories(ctx context.Context, q Query, all bool) (*Page[Repository], error) {
	return List[Repository](ctx, t.Client, t.Path("/repositories"), q, all)
}

// RepositoriesNamed answers the repositories whose full name is name.
func (t *Tenant) RepositoriesNamed(ctx context.Context, name string) ([]Repository, error) {
	page, err := t.Repositories(ctx, Query{"search": {name}}, true)
	if err != nil {
		return nil, err
	}
	var found []Repository
	for _, r := range page.Items {
		if r.FullName == name {
			found = append(found, r)
		}
	}
	return found, nil
}
