package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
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
		Long: "Prints a scan's findings as they are recorded or change, and how it ended.\n" +
			"Exits 4 when the scan failed, or when --fail-on high (or another severity)\n" +
			"finds open findings that severe once it ends: for CI. Ctrl-C stops\n" +
			"following, not the scan. --json prints one event per line.",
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
	c.Flags().StringVar(&failOn, "fail-on", "", "exit 4 if open findings this severe or worse are left: high, medium, low or info")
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
	if err != nil {
		return err
	}
	if a.flags.json {
		if err := a.event("ended", fmt.Appendf(nil, `{"scan":%s}`, end.Raw)); err != nil {
			return err
		}
	} else {
		a.out("%s", endLine(end))
	}
	switch end.Status {
	case "failed":
		return scanError{code: "scan_failed", message: render.Safe(cmp.Or(end.Error, "the scan failed")), told: true}
	case "scanned":
		return a.failOn(ctx, tr, scanID, failOn)
	case "skipped":
		return nil
	}
	return scanError{code: "scan_failed", message: "the scan ended as " + render.Safe(end.Status), told: true}
}

// scanTeller tells each scan event under --json, and otherwise each
// change of the scan's status.
func (a *app) scanTeller() func(api.Scan) {
	said := ""
	return func(s api.Scan) {
		if a.flags.json {
			_ = a.event("scan", s.Raw)
			return
		}
		if s.Status != said {
			said = s.Status
			a.progress("Scan %s: %s.", shortID(s.ID), render.Safe(s.Status))
		}
	}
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
		return scan + " was skipped."
	case "scanned":
	default:
		return scan + " ended as " + render.Safe(s.Status) + "."
	}
	findings := plural(s.FindingsCount, "finding")
	if s.FindingsCount > 0 {
		findings += fmt.Sprintf(" (%d high, %d medium, %d low, %d info)",
			s.BySeverity["high"], s.BySeverity["medium"], s.BySeverity["low"], s.BySeverity["info"])
	}
	return fmt.Sprintf("%s finished: %s, %s.", scan, render.Safe(s.Status), findings)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// failOn is a scanError when open findings at or above severity are
// left in the scan.
func (a *app) failOn(ctx context.Context, tr *api.Tenant, scanID, severity string) error {
	levels, err := severityLevels(severity)
	if err != nil || len(levels) == 0 {
		return err
	}
	page, err := tr.Findings(ctx, api.Query{"scan_id": {scanID}, "status": {"open"}, "severity": levels}, true)
	if err != nil || len(page.Items) == 0 {
		return err
	}
	ids := make([]string, 0, len(page.Items))
	for _, f := range page.Items {
		ids = append(ids, shortID(f.ID))
	}
	return scanError{code: "fail_on", message: fmt.Sprintf("%s at or above %s: %s", plural(len(ids), "finding"), severity, strings.Join(ids, ", "))}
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

// statusTeller says each change of a scan's status on stderr, under
// --json too: what a wait shows while it follows a scan.
func (a *app) statusTeller() func(api.Scan) {
	said := ""
	return func(s api.Scan) {
		if s.Status != said {
			said = s.Status
			a.progress("Scan %s: %s.", shortID(s.ID), render.Safe(s.Status))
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
