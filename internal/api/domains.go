package api

import (
	"context"
	"net/http"
)

// Domain is an email domain of an organization: once verified, its
// addresses sign in through the organization's identity provider.
type Domain struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	VerifiedAt string    `json:"verified_at"` // "" until Vora finds the record.
	Record     DNSRecord `json:"record"`
}

// DNSRecord is the record that proves a domain is the organization's.
type DNSRecord struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Domains is GET /orgs/:org/domains, by name.
func (c *Client) Domains(ctx context.Context, org string) ([]Domain, []byte, error) {
	var out struct {
		Data []Domain `json:"data"`
	}
	raw, err := c.Get(ctx, OrgPath(org)+"/domains", nil, &out)
	if err != nil {
		return nil, nil, err
	}
	return out.Data, raw, nil
}

// AddDomain is POST /orgs/:org/domains.
func (c *Client) AddDomain(ctx context.Context, org, name string) (*Domain, []byte, error) {
	return c.domain(ctx, OrgPath(org)+"/domains", map[string]any{"name": name})
}

// CheckDomain is POST /orgs/:org/domains/:id/check: Vora looks for the
// record now, and answers the domain once it is verified.
func (c *Client) CheckDomain(ctx context.Context, org, id string) (*Domain, []byte, error) {
	return c.domain(ctx, OrgPath(org)+"/domains/"+Seg(id)+"/check", nil)
}

// RemoveDomain is DELETE /orgs/:org/domains/:id.
func (c *Client) RemoveDomain(ctx context.Context, org, id string) error {
	_, err := c.Send(ctx, http.MethodDelete, OrgPath(org)+"/domains/"+Seg(id), nil, nil, nil)
	return err
}

func (c *Client) domain(ctx context.Context, path string, body any) (*Domain, []byte, error) {
	var d Domain
	raw, err := c.Send(ctx, http.MethodPost, path, nil, body, &d)
	if err != nil {
		return nil, nil, err
	}
	return &d, raw, nil
}
