package api

import (
	"context"
	"net/http"
)

// Proposal is the decision Vora read in a merge request thread's reply,
// waiting for a person.
type Proposal struct {
	ID          string  `json:"id"`
	Decision    string  `json:"decision"` // dismiss, accept, conditional or reopen
	ReasonCode  string  `json:"reason_code"`
	Reason      *string `json:"reason"`    // nil for a private repository.
	Condition   *string `json:"condition"` // nil for a private repository.
	AuthorLogin string  `json:"author_login"`
	PostedAt    string  `json:"posted_at"`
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

// ApplyProposal is POST /findings/<id>/proposal/apply: the proposed
// change, made as the caller.
func (t *Tenant) ApplyProposal(ctx context.Context, id string) (*Finding, []byte, error) {
	return t.proposal(ctx, id, "apply")
}

// IgnoreProposal is POST /findings/<id>/proposal/ignore.
func (t *Tenant) IgnoreProposal(ctx context.Context, id string) (*Finding, []byte, error) {
	return t.proposal(ctx, id, "ignore")
}

func (t *Tenant) proposal(ctx context.Context, id, action string) (*Finding, []byte, error) {
	var f Finding
	raw, err := t.Client.Send(ctx, http.MethodPost, t.Path("/findings/"+Seg(id)+"/proposal/"+action), nil, map[string]any{}, &f)
	if err != nil {
		return nil, nil, err
	}
	return &f, raw, nil
}
