package api

import (
	"context"
	"strings"
)

// Proposal is a decision waiting for a person: read by Vora in a merge
// request thread's reply, or filed by an agent.
type Proposal struct {
	ID          string  `json:"id"`
	Decision    string  `json:"decision"` // dismiss, accept, conditional or reopen
	Provider    string  `json:"provider"` // The thread's host, carried or agent.
	ReasonCode  string  `json:"reason_code"`
	Reason      *string `json:"reason"`    // nil for a private repository.
	Condition   *string `json:"condition"` // nil for a private repository.
	Evidence    *string `json:"evidence"`  // An agent's, on a finding read on its own.
	AuthorLogin string  `json:"author_login"`
	PostedAt    string  `json:"posted_at"`
}

// Author names who proposed it: @login, or a token by its name.
func (p *Proposal) Author() string { return author(p.AuthorLogin) }

// Author names who replied: @login, or a token by its name.
func (r *Reply) Author() string { return author(r.AuthorLogin) }

// author is login with an @, unless it is a token's name ("agent:
// laptop"), which holds a space as no login does.
func author(login string) string {
	if login == "" || strings.Contains(login, " ") {
		return login
	}
	return "@" + strings.TrimPrefix(login, "@")
}

// Reply is one reply left in the thread Vora opened for a finding.
type Reply struct {
	ID          string  `json:"id"`
	Decision    string  `json:"decision"`
	ReasonCode  string  `json:"reason_code"`
	State       string  `json:"state"` // pending, applied, ignored, superseded or stored
	AuthorLogin string  `json:"author_login"`
	PostedAt    string  `json:"posted_at"`
	Text        *string `json:"text"` // nil for a private repository.
}

// Replies is GET /findings/<id>/replies, newest first.
func (t *Tenant) Replies(ctx context.Context, id string) ([]Reply, []byte, error) {
	var out struct {
		Data []Reply `json:"data"`
	}
	raw, err := t.Client.Get(ctx, t.Path("/findings/"+Seg(id)+"/replies"), nil, &out)
	if err != nil {
		return nil, nil, err
	}
	return out.Data, raw, nil
}

// Propose is POST /findings/<id>/proposal: a decision filed for a person
// to make; the finding doesn't change.
func (t *Tenant) Propose(ctx context.Context, id string, body map[string]any) (*Finding, []byte, error) {
	return t.changeFinding(ctx, id, "proposal", body)
}

// ApplyProposal is POST /findings/<id>/proposal/apply: the proposed
// change, made as the caller.
func (t *Tenant) ApplyProposal(ctx context.Context, id string) (*Finding, []byte, error) {
	return t.changeFinding(ctx, id, "proposal/apply", nil)
}

// IgnoreProposal is POST /findings/<id>/proposal/ignore.
func (t *Tenant) IgnoreProposal(ctx context.Context, id string) (*Finding, []byte, error) {
	return t.changeFinding(ctx, id, "proposal/ignore", nil)
}
