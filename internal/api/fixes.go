package api

import "context"

// Fixed is GET /findings/<id>/fixed: whether a branch's or a commit's
// latest scan still reports a repository finding. Verdict is fixed,
// not_reviewed (not reported by a scan that didn't review its file),
// present, not_scanned, scanning or failed; Scan is nil when there is
// none, Match when the finding isn't there.
type Fixed struct {
	Verdict string   `json:"verdict"`
	Finding Finding  `json:"finding"`
	Scan    *Scan    `json:"scan"`
	Match   *Finding `json:"match"`
	Raw     []byte   `json:"-"`
}

// Fixed asks whether the branch ref, or else the commit sha, fixed the
// finding id.
func (t *Tenant) Fixed(ctx context.Context, id, ref, sha string) (*Fixed, error) {
	var f Fixed
	raw, err := t.Client.Get(ctx, t.Path("/findings/"+Seg(id)+"/fixed"), Query{"ref": {ref}, "sha": {sha}}, &f)
	if err != nil {
		return nil, err
	}
	f.Raw = raw
	return &f, nil
}

// Remaining is a repository finding a scan still reports, with the
// scan's own finding for it.
type Remaining struct {
	Finding Finding `json:"finding"`
	Match   Finding `json:"match"`
}

// Comparison is GET /scans/<id>/compare: what a branch's or a commit's
// finished scan fixed, left and brought, against the repository's
// findings. NotReviewed are those it doesn't report in files it didn't
// review. Lists stop at 500; Counts are exact.
type Comparison struct {
	Scan   Scan `json:"scan"`
	Counts struct {
		Fixed       int  `json:"fixed"`
		NotReviewed *int `json:"not_reviewed"` // nil: this Vora doesn't say.
		Remaining   int  `json:"remaining"`
		New         int  `json:"new"`
	} `json:"counts"`
	Fixed       []Finding   `json:"fixed"`
	NotReviewed []Finding   `json:"not_reviewed"`
	Remaining   []Remaining `json:"remaining"`
	New         []Finding   `json:"new"`
	Truncated   bool        `json:"truncated"`
	Raw         []byte      `json:"-"`
}

// Compare compares the scan scanID with the repository's findings.
func (t *Tenant) Compare(ctx context.Context, scanID string) (*Comparison, error) {
	var c Comparison
	raw, err := t.Client.Get(ctx, t.Path("/scans/"+Seg(scanID)+"/compare"), nil, &c)
	if err != nil {
		return nil, err
	}
	c.Raw = raw
	return &c, nil
}
