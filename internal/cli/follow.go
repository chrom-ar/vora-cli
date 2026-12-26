package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/channel"
	"github.com/chrom-ar/vora-cli/internal/follow"
	"github.com/chrom-ar/vora-cli/internal/render"
	"github.com/spf13/cobra"
)

func newScansFollowCmd(a *app) *cobra.Command {
	var failOn string
	c := &cobra.Command{
		Use:   "follow <id|url>",
		Short: "Follow a scan live until it ends",
		Long: "Prints a scan's findings as they are recorded or change, how it ended and what\n" +
			"it didn't review. Exits 4 when the scan failed. For CI, --fail-on high (or\n" +
			"another severity) also exits 4 when findings that severe still need action\n" +
			"(open, acknowledged or to verify; for a pull request, from any of its scans),\n" +
			"when a merge request breaks the condition a risk was accepted on, or when\n" +
			"something wasn't reviewed: some files, or all of them in a scan that was\n" +
			"skipped or waits for approval. Ctrl-C stops following, not the scan. --json\n" +
			"prints one event per line.",
		Example: "  vora scans follow 0f81d935-f69b-47e2-9da3-2e5f54f5e7f0\n" +
			"  vora scans follow 0f81d935 --fail-on high --json",
		Args: oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := oneOf("severity", failOn, severities...); err != nil {
				return err
			}
			id, err := a.scanRef(args[0])
			if err != nil {
				return err
			}
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			a.forbidden = "read findings"
			if id, err = fullScanID(cmd.Context(), tr, id); err != nil {
				return err
			}
			return a.followScan(cmd.Context(), tr, id, failOn)
		},
	}
	c.Flags().StringVar(&failOn, "fail-on", "", "exit 4 if findings this severe or worse need action, or something wasn't reviewed: high, medium, low or info")
	return c
}

// scanREST is follow.REST for one scan.
type scanREST struct {
	tr *api.Tenant
	id string
}

func (s scanREST) Scan(ctx context.Context) (*api.Scan, error) {
	scan, _, err := s.tr.Scan(ctx, s.id)
	return scan, err
}

func (s scanREST) Findings(ctx context.Context) ([]api.Finding, error) {
	return s.tr.ScanFindings(ctx, s.id)
}

// followScan follows a scan until it ends, then checks --fail-on.
func (a *app) followScan(ctx context.Context, tr *api.Tenant, scanID, failOn string) error {
	a.forbidden = "read findings"
	end, err := a.liveScan(ctx, tr, scanID, a.scanTeller(), a.tellFinding)
	unconfirmed := errors.Is(err, follow.ErrUnconfirmed)
	if err != nil && !unconfirmed {
		return err
	}
	if unconfirmed {
		a.warn("%s, so what it reviewed isn't known: vora scans show %s", err, render.Safe(scanID))
	}
	if a.flags.json {
		if err := a.event("ended", fmt.Appendf(nil, `{"scan":%s}`, end.Raw)); err != nil {
			return err
		}
	} else {
		a.out("%s", endLine(end))
		a.notReviewed(end)
		a.brokenConditions(end)
	}
	switch end.Status {
	case "failed":
		return scanError{code: "scan_failed", message: render.Safe(cmp.Or(end.Error, "the scan failed")), told: true}
	case "scanned":
		if err := a.failOn(ctx, tr, end, failOn); err != nil {
			return err
		}
		if unconfirmed && failOn != "" {
			return cannotPass("not_reviewed", "what the scan reviewed isn't known")
		}
		return nil
	case "skipped":
		switch {
		case failOn == "":
			return nil
		case end.NeedsApproval:
			return cannotPass("needs_approval", "the scan waits for approval")
		}
		return cannotPass("not_reviewed", "the scan was skipped")
	}
	return scanError{code: "scan_failed", message: "the scan ended as " + render.Safe(end.Status), told: true}
}

// scanTeller tells each scan event under --json, and otherwise each
// change of the scan's status or batches.
func (a *app) scanTeller() func(api.Scan) {
	if a.flags.json {
		return func(s api.Scan) { _ = a.event("scan", s.Raw) }
	}
	return a.statusTeller()
}

func (a *app) tellFinding(f api.Finding) {
	if a.flags.json {
		_ = a.event("finding", f.Raw)
		return
	}
	a.out("%s", a.findingLine(f))
}

// findingLine is a finding as it is seen: when, how severe, what and
// where, and its status unless it is open.
func (a *app) findingLine(f api.Finding) string {
	at := render.Time(cmp.Or(f.StatusChangedAt, f.InsertedAt), a.loc(), "15:04:05")
	line := fmt.Sprintf("%s  %s  %s (%s) %s", at, render.Safe(f.Severity), render.Safe(f.Title), shortID(f.ID), render.Safe(where(f)))
	if f.Status != "open" {
		line += " — " + render.Safe(f.Status)
		if f.StatusReasonCode != "" {
			line += " (" + render.Safe(f.StatusReasonCode) + ")"
		}
	}
	return line
}

// endLine says how the scan ended.
func endLine(s *api.Scan) string {
	scan := scanTitle(s)
	switch s.Status {
	case "failed":
		if s.Error == "" {
			return scan + " failed."
		}
		return scan + " failed: " + strings.TrimSuffix(render.Safe(s.Error), ".") + "."
	case "skipped":
		if s.NeedsApproval {
			return scan + " waits for approval, so nothing was reviewed: vora scans approve " + render.Safe(s.ID)
		}
		if s.Error != "" {
			return scan + " was skipped: " + endSentence(render.Safe(s.Error))
		}
		return scan + " was skipped."
	case "scanned":
	default:
		return scan + " ended as " + render.Safe(s.Status) + "."
	}
	ended := render.Safe(s.Status) + ", " + plural(s.FindingsCount, "finding")
	if s.NothingToReview() {
		ended = "there was nothing to review"
	}
	if decide := decideText(s); decide != "" {
		ended += "; to decide: " + decide
	}
	return fmt.Sprintf("%s finished: %s.", scan, ended)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// event is one line of follow --json: {"event": name, "data": Vora's
// JSON as is}.
func (a *app) event(name string, data json.RawMessage) error {
	return a.jsonLine(fmt.Appendf(nil, `{"event":%q,"data":%s}`, name, data))
}

// jsonLine prints JSON compact, on one line.
func (a *app) jsonLine(data []byte) error {
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return err
	}
	compact.WriteByte('\n')
	_, err := a.env.Stdout.Write(compact.Bytes())
	return err
}

// liveScan follows the scan scanID until it ends, telling each scan and
// finding event, and returns how it ended.
func (a *app) liveScan(ctx context.Context, tr *api.Tenant, scanID string, scan func(api.Scan), finding func(api.Finding)) (*api.Scan, error) {
	s, err := a.resolve()
	if err != nil {
		return nil, err
	}
	return follow.Run(ctx, follow.Options{
		REST: scanREST{tr, scanID},
		Dial: func(ctx context.Context, onPush func(channel.Push)) (*channel.Conn, error) {
			return channel.Dial(ctx, channel.Options{
				URL: s.url, Token: s.token.Reveal(), UserAgent: a.userAgent(),
				HTTPClient: a.env.HTTPClient, OnPush: onPush,
			})
		},
		URL:     s.url,
		Topic:   "scan:" + tr.Org + "/" + tr.Workspace + "/" + scanID,
		Scan:    scan,
		Finding: finding,
		Reconnecting: func(in time.Duration, cause error) {
			a.progress("The live stream dropped (%s); trying again in %s.", render.Safe(cause.Error()), in)
		},
		RetryingREST: func(in time.Duration, cause error) {
			a.progress("Vora didn't answer (%s); trying again in %s.", render.Safe(cause.Error()), in)
		},
		Sleep: a.env.Sleep,
	})
}

// statusTeller says each change of a scan's status or batches on stderr, under
// --json too: what a wait shows while it follows a scan.
func (a *app) statusTeller() func(api.Scan) {
	said, batches := "", ""
	return func(s api.Scan) {
		if s.Status != said {
			said = s.Status
			a.progress("Scan %s: %s.", shortID(s.ID), render.Safe(s.Status))
		}
		if now := batchesText(s.Batches); now != batches && now != "" && !s.Over() {
			batches = now
			a.progress("Scan %s: batches %s.", shortID(s.ID), now)
		}
	}
}

// scanTitle names a scan: "Scan 0f81d935 of acme/api on master", and
// where its findings are kept apart, if they are.
func scanTitle(s *api.Scan) string {
	title := fmt.Sprintf("Scan %s of %s on %s", shortID(s.ID), render.Safe(s.Repository.FullName), render.Safe(s.Target()))
	if apart := keptApart(s.Scope); apart != "" {
		title += " (" + apart + ")"
	}
	return title
}
