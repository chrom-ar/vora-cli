package api

import (
	"context"
	"net/http"
	"strconv"
	"time"
)

// ProverRun is one run of Vora's prover over a scan's findings.
type ProverRun struct {
	ID                string     `json:"id"`
	Status            string     `json:"status"`
	Executor          string     `json:"executor"`
	HeadSHA           string     `json:"head_sha"`
	ScanID            string     `json:"scan_id"`
	Repository        Repository `json:"repository"`
	ProvedCount       int        `json:"proved_count"`
	RefutedCount      int        `json:"refuted_count"`
	InconclusiveCount int        `json:"inconclusive_count"`
	StartedAt         *time.Time `json:"started_at"`
	CompletedAt       *time.Time `json:"completed_at"`
	DurationMS        *int64     `json:"duration_ms"`
	TotalCostUSD      *float64   `json:"total_cost_usd"`
	RunURL            string     `json:"run_url"`
	// Attempts is each finding's latest attempt, read on its own.
	Attempts []ProverAttempt `json:"attempts"`
	Raw      []byte          `json:"-"`
}

// ProverFinding is the finding an attempt is about, in short.
type ProverFinding struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Severity   string `json:"severity"`
	Category   string `json:"category"`
	Status     string `json:"status"`
	FilePath   string `json:"file_path"`
	LineStart  *int   `json:"line_start"`
	FindingURL string `json:"finding_url"`
}

// ProverAttempt is one try at proving a finding.
type ProverAttempt struct {
	ID               string        `json:"id"`
	FindingID        string        `json:"finding_id"`
	ProverRunID      string        `json:"prover_run_id"`
	AttemptNumber    int           `json:"attempt_number"`
	Status           string        `json:"status"`
	Conclusion       string        `json:"conclusion"`
	ManualConclusion *string       `json:"manual_conclusion"`
	FixStatus        string        `json:"fix_status"`
	PocDescription   *string       `json:"poc_description"`
	ErrorText        *string       `json:"error_text"`
	StartedAt        *time.Time    `json:"started_at"`
	FinishedAt       *time.Time    `json:"finished_at"`
	DurationMS       *int64        `json:"duration_ms"`
	CostUSD          *float64      `json:"cost_usd"`
	AttemptURL       string        `json:"attempt_url"`
	Finding          ProverFinding `json:"finding"`
	Raw              []byte        `json:"-"`
}

// Ended reports whether the attempt is over: neither queued nor running.
func (a ProverAttempt) Ended() bool { return a.Status != "queued" && a.Status != "running" }

// Verdict is the attempt's conclusion: one set by hand wins.
func (a ProverAttempt) Verdict() string {
	if a.ManualConclusion != nil && *a.ManualConclusion != "" {
		return *a.ManualConclusion
	}
	return a.Conclusion
}

// ProverRuns is GET /prover/runs, newest first.
type ProverRuns struct {
	Runs  []ProverRun `json:"runs"`
	Count int         `json:"count"`
	Raw   []byte      `json:"-"`
}

// FindingProver is GET /findings/<id>/prover: a finding, its latest
// attempt (nil when it was never tried), and the number of an attempt
// waiting in the prover's queue, which has no attempt yet.
type FindingProver struct {
	Finding       ProverFinding  `json:"finding"`
	LatestAttempt *ProverAttempt `json:"latest_attempt"`
	QueuedAttempt *int           `json:"queued_attempt"`
	Raw           []byte         `json:"-"`
}

// Queued is the attempt waiting in the queue, or started (the one the
// caller started, 0 for none) while Vora shows no attempt that recent;
// 0 when none is waiting.
func (f *FindingProver) Queued(started int) int {
	n := started
	if f.QueuedAttempt != nil {
		n = max(n, *f.QueuedAttempt)
	}
	if f.LatestAttempt != nil && f.LatestAttempt.AttemptNumber >= n {
		return 0
	}
	return n
}

// ProverStart is the answer to starting an attempt.
type ProverStart struct {
	FindingID     string `json:"finding_id"`
	AttemptNumber int    `json:"attempt_number"`
	FindingURL    string `json:"finding_url"`
	Raw           []byte `json:"-"`
}

// ProverRuns lists the workspace's prover runs; limit 0 is Vora's default.
func (t *Tenant) ProverRuns(ctx context.Context, limit int) (*ProverRuns, error) {
	q := Query{}
	if limit > 0 {
		q["limit"] = []string{strconv.Itoa(limit)}
	}
	return send[ProverRuns](ctx, t, http.MethodGet, "/prover/runs", q, func(r *ProverRuns, raw []byte) { r.Raw = raw })
}

// ProverRun is one run, with its attempts.
func (t *Tenant) ProverRun(ctx context.Context, id string) (*ProverRun, error) {
	return send[ProverRun](ctx, t, http.MethodGet, "/prover/runs/"+Seg(id), nil, func(r *ProverRun, raw []byte) { r.Raw = raw })
}

// ProverAttempt is one attempt.
func (t *Tenant) ProverAttempt(ctx context.Context, id string) (*ProverAttempt, error) {
	return send[ProverAttempt](ctx, t, http.MethodGet, "/prover/attempts/"+Seg(id), nil, func(a *ProverAttempt, raw []byte) { a.Raw = raw })
}

// FindingProver is a finding's latest attempt.
func (t *Tenant) FindingProver(ctx context.Context, id string) (*FindingProver, error) {
	return send[FindingProver](ctx, t, http.MethodGet, "/findings/"+Seg(id)+"/prover", nil, func(f *FindingProver, raw []byte) { f.Raw = raw })
}

// StartProver asks Vora to try proving the finding id.
func (t *Tenant) StartProver(ctx context.Context, id string) (*ProverStart, error) {
	return send[ProverStart](ctx, t, http.MethodPost, "/findings/"+Seg(id)+"/prover", nil, func(s *ProverStart, raw []byte) { s.Raw = raw })
}

// send asks Vora at the workspace's suffix and keeps the raw answer; a
// POST sends an empty object.
func send[T any](ctx context.Context, t *Tenant, method, suffix string, q Query, keep func(*T, []byte)) (*T, error) {
	var out T
	var body any
	if method == http.MethodPost {
		body = map[string]string{}
	}
	raw, err := t.Client.Send(ctx, method, t.Path(suffix), q, body, &out)
	if err != nil {
		return nil, err
	}
	keep(&out, raw)
	return &out, nil
}
