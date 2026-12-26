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
// it also says why it failed and what it reviewed.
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
	PullRequest *PullRequest `json:"pull_request"`
	Private     bool         `json:"private"`
	// NeedsApproval: a skipped scan of an outsider's pull request, which
	// waits for a person to approve it.
	NeedsApproval bool     `json:"needs_approval"`
	Full          bool     `json:"full"`        // It reviews every file, in batches.
	FilesCount    *int     `json:"files_count"` // nil: not counted yet, or an old scan.
	Batches       *Batches `json:"batches"`     // nil for a scan that isn't full, or not counted yet.
	// Coverage is nil in lists, while the scan runs and when it isn't known.
	Coverage *Coverage `json:"coverage"`
	// BrokenConditions is only in a scan read on its own.
	BrokenConditions []BrokenCondition `json:"broken_conditions"`
	// FindingsCount is what this scan found. BySeverity is what still needs
	// action: for a pull request, whichever of its scans found it.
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

// Batches is how far a full scan got. The files of a failed one weren't
// reviewed.
type Batches struct {
	Total  int `json:"total"`
	Done   int `json:"done"`
	Failed int `json:"failed"`
}

// BrokenCondition is an accepted finding whose condition a merge request
// breaks (Verdict broken) or leaves unconfirmed (unknown).
type BrokenCondition struct {
	FindingID   string `json:"finding_id"`
	Title       string `json:"title"`
	Condition   string `json:"condition"`
	Verdict     string `json:"verdict"`
	Explanation string `json:"explanation"`
}

// Coverage is how many files a scan had to review and did, and the paths of
// the rest: a private scan has only the numbers.
type Coverage struct {
	Files       int      `json:"files"`
	Reviewed    int      `json:"reviewed"`
	NotReviewed []string `json:"not_reviewed"`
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

// Incomplete reports whether the scan finished without reviewing all it
// had to. A scan that doesn't say isn't incomplete.
func (s *Scan) Incomplete() bool {
	if s.Status != "scanned" {
		return false
	}
	c := s.Coverage
	return s.Batches != nil && s.Batches.Failed > 0 || c != nil && (c.Reviewed < c.Files || len(c.NotReviewed) > 0)
}

// NothingToReview reports whether the scan counted its files and had none.
func (s *Scan) NothingToReview() bool { return s.FilesCount != nil && *s.FilesCount == 0 }

// StatusText is a scan's status in a table, with what a bare "scanned" or
// "skipped" would hide.
func (s *Scan) StatusText() string {
	switch {
	case s.NeedsApproval:
		return "waiting for approval"
	case s.Status == "scanned" && s.Batches != nil && s.Batches.Failed == 1:
		return "scanned, 1 batch failed"
	case s.Status == "scanned" && s.Batches != nil && s.Batches.Failed > 1:
		return fmt.Sprintf("scanned, %d batches failed", s.Batches.Failed)
	}
	return s.Status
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

// FindingsText is a scan's findings in a table: "12 (2 high to decide)", the
// high ones counted only when there are some.
func (s *Scan) FindingsText() string {
	text := strconv.Itoa(s.FindingsCount)
	if s.BySeverity["high"] > 0 {
		text += fmt.Sprintf(" (%d high to decide)", s.BySeverity["high"])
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

// ApproveScan is POST /scans/<id>/approve: it approves the outsider's pull
// request the scan waits on, and answers the scan it queued.
func (t *Tenant) ApproveScan(ctx context.Context, id string) (*Scan, []byte, error) {
	return setting[Scan](ctx, t, http.MethodPost, "/scans/"+Seg(id)+"/approve", nil)
}

// Estimate is what a full scan of a repository's default branch would take.
// Status is counting, ready or failed; the numbers are 0 until ready.
type Estimate struct {
	Status  string  `json:"status"`
	HeadSHA string  `json:"head_sha"`
	Files   int     `json:"files"`
	Batches int     `json:"batches"`
	CostUSD float64 `json:"cost_usd"`
	Seconds int     `json:"seconds"`
}

// Estimate is GET /repositories/<id>/estimate.
func (t *Tenant) Estimate(ctx context.Context, repositoryID string) (*Estimate, []byte, error) {
	return setting[Estimate](ctx, t, http.MethodGet, "/repositories/"+Seg(repositoryID)+"/estimate", nil)
}
