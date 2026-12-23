package api

import (
	"context"
	"encoding/json"
	"net/http"
)

// CredentialCheck is what a service answered about the leaked credential a
// finding points at. Pending: someone marked it rotated after that answer.
type CredentialCheck struct {
	State     string   `json:"state"`
	Hosts     []string `json:"hosts"`
	Reason    string   `json:"reason"`
	CheckedAt string   `json:"checked_at"`
	Pending   bool     `json:"pending"`
}

// CredentialHost is an address Vora may ask whether a leaked credential
// still works. Only one of kind gitlab can change.
type CredentialHost struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	URL    string `json:"url"`
	Prefix string `json:"prefix"` // A self-managed GitLab's own token prefix.
	Name   string `json:"name"`
}

// CredentialProposal is a way to check a credential, for a person to decide.
// FilePath and Line are what the proposer cited: Vora didn't verify them.
type CredentialProposal struct {
	ID         string `json:"id"`
	FindingID  string `json:"finding_id"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Domain     string `json:"domain"`
	URL        string `json:"url"`
	Header     string `json:"header"`
	FilePath   string `json:"file_path"`
	Line       int    `json:"line"`
	State      string `json:"state"`
	ProposedBy string `json:"proposed_by"` // "" when a scan did.
}

// CredentialHosts is GET /credential-hosts.
func (t *Tenant) CredentialHosts(ctx context.Context) ([]CredentialHost, []byte, error) {
	return data[CredentialHost](ctx, t, "/credential-hosts")
}

// AddCredentialHost is POST /credential-hosts with a GitLab's url and prefix.
func (t *Tenant) AddCredentialHost(ctx context.Context, body map[string]any) (*CredentialHost, []byte, error) {
	return setting[CredentialHost](ctx, t, http.MethodPost, "/credential-hosts", body)
}

// UpdateCredentialHost is PATCH /credential-hosts/<id> with any of url and
// prefix.
func (t *Tenant) UpdateCredentialHost(ctx context.Context, id string, body map[string]any) (*CredentialHost, []byte, error) {
	return setting[CredentialHost](ctx, t, http.MethodPatch, "/credential-hosts/"+Seg(id), body)
}

// RemoveCredentialHost is DELETE /credential-hosts/<id>.
func (t *Tenant) RemoveCredentialHost(ctx context.Context, id string) error {
	_, err := t.Client.Send(ctx, http.MethodDelete, t.Path("/credential-hosts/"+Seg(id)), nil, nil, nil)
	return err
}

// CredentialBranches is GET /credential-branches: the patterns checked
// besides the default branch.
func (t *Tenant) CredentialBranches(ctx context.Context) ([]string, []byte, error) {
	return t.credentialBranches(ctx, http.MethodGet, nil)
}

// SetCredentialBranches is PUT /credential-branches: exactly these patterns.
func (t *Tenant) SetCredentialBranches(ctx context.Context, branches []string) ([]string, []byte, error) {
	return t.credentialBranches(ctx, http.MethodPut, map[string]any{"branches": branches})
}

func (t *Tenant) credentialBranches(ctx context.Context, method string, body map[string]any) ([]string, []byte, error) {
	b, raw, err := setting[struct {
		Branches []string `json:"branches"`
	}](ctx, t, method, "/credential-branches", body)
	if err != nil {
		return nil, nil, err
	}
	return b.Branches, raw, nil
}

// CredentialProposals is GET /credential-proposals: pending and dismissed,
// newest first.
func (t *Tenant) CredentialProposals(ctx context.Context) ([]CredentialProposal, []byte, error) {
	return data[CredentialProposal](ctx, t, "/credential-proposals")
}

// ProposeCredentialCheck is POST /findings/<id>/credential-check. The answer
// has only the proposal's ID, Domain and State.
func (t *Tenant) ProposeCredentialCheck(ctx context.Context, findingID string, body map[string]any) (*CredentialProposal, []byte, error) {
	return setting[CredentialProposal](ctx, t, http.MethodPost, "/findings/"+Seg(findingID)+"/credential-check", body)
}

// AcceptCredentialProposal is POST /credential-proposals/<id>/accept: Vora
// sends leaked credentials to that address within seconds. A custom one
// needs its domain.
func (t *Tenant) AcceptCredentialProposal(ctx context.Context, id, domain string) (*CredentialHost, []byte, error) {
	body := map[string]any{}
	if domain != "" {
		body["domain"] = domain
	}
	return setting[CredentialHost](ctx, t, http.MethodPost, "/credential-proposals/"+Seg(id)+"/accept", body)
}

// DismissCredentialProposal is POST /credential-proposals/<id>/dismiss.
func (t *Tenant) DismissCredentialProposal(ctx context.Context, id string) (*CredentialProposal, []byte, error) {
	return setting[CredentialProposal](ctx, t, http.MethodPost, "/credential-proposals/"+Seg(id)+"/dismiss", map[string]any{})
}

// RestoreCredentialProposal is POST /credential-proposals/<id>/restore: a
// dismissed one waits again.
func (t *Tenant) RestoreCredentialProposal(ctx context.Context, id string) (*CredentialProposal, []byte, error) {
	return setting[CredentialProposal](ctx, t, http.MethodPost, "/credential-proposals/"+Seg(id)+"/restore", map[string]any{})
}

// Items is the elements of a list's answer, each as Vora sent it.
func Items(raw []byte) ([]json.RawMessage, error) {
	var out struct {
		Data []json.RawMessage `json:"data"`
	}
	err := json.Unmarshal(raw, &out)
	return out.Data, err
}
