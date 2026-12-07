package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Scan is one scan of a repository, as a list shows it; read on its own
// it also says why it failed.
type Scan struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	TargetKind string `json:"target_kind"`
	Ref        string `json:"ref"`
	// Scope is "" for the repository's findings, else branch:<name> or
	// commit:<sha>: a requested scan whose findings are kept apart.
	Scope      string `json:"scope"`
	HeadSHA    string `json:"head_sha"`
	BaseSHA    string `json:"base_sha"`
	Repository struct {
		ID       string `json:"id"`
		FullName string `json:"full_name"`
	} `json:"repository"`
	PullRequest   *PullRequest   `json:"pull_request"`
	Private       bool           `json:"private"`
	FindingsCount int            `json:"findings_count"`
	BySeverity    map[string]int `json:"by_severity"`
	StartedAt     string         `json:"started_at"`
	CompletedAt   string         `json:"completed_at"`
	WebURL        string         `json:"web_url"`
	Error         string         `json:"error"`

	Raw json.RawMessage `json:"-"` // The scan as Vora sent it.
}

// UnmarshalJSON decodes a scan and keeps its JSON in Raw.
func (s *Scan) UnmarshalJSON(b []byte) error {
	type plain Scan
	if err := json.Unmarshal(b, (*plain)(s)); err != nil {
		return err
	}
	s.Raw = slices.Clone(b)
	return nil
}

// PullRequest is the merge request a scan is of, as the API names it.
type PullRequest struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
}

// Over reports whether the scan has ended.
func (s *Scan) Over() bool {
	switch s.Status {
	case "scanned", "failed", "skipped":
		return true
	}
	return false
}

// Branch is a ref as people name it: refs/heads/master is master.
func Branch(ref string) string { return strings.TrimPrefix(ref, "refs/heads/") }

// Target is what was scanned: the branch or tag, #<number> for a merge
// request, or the first twelve characters of the commit.
func (s *Scan) Target() string {
	switch {
	case s.PullRequest != nil:
		return "#" + strconv.Itoa(s.PullRequest.Number)
	case s.Ref != "":
		return Branch(s.Ref)
	case len(s.HeadSHA) > 12:
		return s.HeadSHA[:12]
	case s.HeadSHA != "":
		return s.HeadSHA
	}
	return ""
}

// FindingsText is a scan's findings in a table: "12 (2 high)", the high
// ones counted only when there are some.
func (s *Scan) FindingsText() string {
	text := strconv.Itoa(s.FindingsCount)
	if s.BySeverity["high"] > 0 {
		text += fmt.Sprintf(" (%d high)", s.BySeverity["high"])
	}
	return text
}

// StartScan is what POST /scans takes: the repository, and exactly one
// of a branch, a commit or a merge request.
type StartScan struct {
	RepositoryID string
	Ref          string
	SHA          string
	PullRequest  int
}

func (s StartScan) body() map[string]any {
	body := map[string]any{"repository_id": s.RepositoryID}
	switch {
	case s.Ref != "":
		body["ref"] = s.Ref
	case s.SHA != "":
		body["sha"] = s.SHA
	case s.PullRequest != 0:
		body["pull_request"] = s.PullRequest
	}
	return body
}

// Scans is GET /scans.
func (t *Tenant) Scans(ctx context.Context, q Query, all bool) (*Page[Scan], error) {
	return List[Scan](ctx, t.Client, t.Path("/scans"), q, all)
}

// Scan is GET /scans/<id>.
func (t *Tenant) Scan(ctx context.Context, id string) (*Scan, []byte, error) {
	var s Scan
	raw, err := t.Client.Get(ctx, t.Path("/scans/"+Seg(id)), nil, &s)
	if err != nil {
		return nil, nil, err
	}
	return &s, raw, nil
}

// StartScan is POST /scans: 202 with the scan, in progress.
func (t *Tenant) StartScan(ctx context.Context, body StartScan) (*Scan, []byte, error) {
	var s Scan
	raw, err := t.Client.Send(ctx, http.MethodPost, t.Path("/scans"), nil, body.body(), &s)
	if err != nil {
		return nil, nil, err
	}
	return &s, raw, nil
}
