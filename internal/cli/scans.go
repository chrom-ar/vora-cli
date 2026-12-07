package cli

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
	"github.com/spf13/cobra"
)

var scanStatuses = []string{"in_progress", "scanned", "failed", "skipped"}

func newScansCmd(a *app) *cobra.Command {
	return group("scans", "The scans of this workspace", "  vora scans list\n  vora scans show <id>\n  vora scans start acme/api --ref main",
		newScansListCmd(a), newScansShowCmd(a), newScansStartCmd(a), newScansFollowCmd(a), newScansCompareCmd(a))
}

func newScansListCmd(a *app) *cobra.Command {
	var l listFlags
	var status, ref, scope string
	c := &cobra.Command{
		Use:     "list",
		Short:   "This workspace's scans, newest first",
		Example: "  vora scans list\n  vora scans list --status failed --json\n  vora scans list acme/api",
		Args:    optionalArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := oneOf("scan status", status, scanStatuses...); err != nil {
				return err
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read findings"
			query := api.Query{"status": {status}, "ref": {ref}, "scope": {scope}}
			if len(args) == 1 {
				r, err := a.repository(ctx, tr, args[0])
				if err != nil {
					return err
				}
				query["repository_id"] = []string{r.ID}
			}
			return printList(ctx, a, tr, "/scans", query, &l,
				func(scans []api.Scan) string { return scanTable(scans, a.env.Now()) },
				"No scans yet. Start one: vora scans start <repository> --ref <branch>")
		},
	}
	l.add(c)
	c.Flags().StringVar(&status, "status", "", "only these: in_progress, scanned, failed or skipped")
	c.Flags().StringVar(&ref, "ref", "", "only scans of this branch or tag")
	c.Flags().StringVar(&scope, "scope", "", "only scans kept apart for branch:<name> or commit:<sha>")
	return c
}

// scanTable is a page of scans: eight characters of each id, its
// status, repository, target, age and findings.
func scanTable(scans []api.Scan, now time.Time) string {
	rows := make([][]string, 0, len(scans))
	for _, s := range scans {
		rows = append(rows, []string{shortID(s.ID), s.Status, s.Repository.FullName, s.Target(), render.Ago(s.StartedAt, now), s.FindingsText()})
	}
	return render.Table([]string{"SCAN", "STATUS", "REPOSITORY", "TARGET", "STARTED", "FINDINGS"}, rows)
}

func newScansShowCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "show <id|url>",
		Short: "One scan: what it scanned, how it ended, its findings",
		Long: "Prints a scan: its status, commit, times, findings by severity and, when it\n" +
			"failed, why. The scan is its id, its first eight or more characters, or\n" +
			"its web address on the Vora in use.",
		Example: "  vora scans show 0f81d935-f69b-47e2-9da3-2e5f54f5e7f0\n" +
			"  vora scans show https://app.vora.chrom.ar/scans/0f81d935-… --json",
		Args: oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := a.scanRef(args[0])
			if err != nil {
				return err
			}
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			a.forbidden = "read findings"
			s, raw, err := tr.Scan(cmd.Context(), id)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.out("Scan %s of %s on %s", shortID(s.ID), render.Safe(s.Repository.FullName), render.Safe(s.Target()))
			when := func(iso string) string { return render.Time(iso, a.loc(), "2 Jan 2006 15:04") }
			findings := "none"
			if s.FindingsCount > 0 {
				findings = fmt.Sprintf("%d: %d high, %d medium, %d low, %d info",
					s.FindingsCount, s.BySeverity["high"], s.BySeverity["medium"], s.BySeverity["low"], s.BySeverity["info"])
			}
			for _, line := range [][2]string{
				{"Status", s.Status}, {"Scope", keptApart(s.Scope)}, {"Commit", s.HeadSHA}, {"Started", when(s.StartedAt)},
				{"Finished", when(s.CompletedAt)}, {"Findings", findings}, {"Error", s.Error}, {"URL", s.WebURL},
			} {
				if line[1] != "" {
					a.out("%-12s %s", line[0], render.Safe(line[1]))
				}
			}
			return nil
		},
	}
}

func newScansStartCmd(a *app) *cobra.Command {
	var ref, sha, pr, failOn string
	var followIt bool
	c := &cobra.Command{
		Use:   "start <repository>",
		Short: "Start a scan of a branch, a commit or a merge request",
		Long: "Starts a scan now, of a branch (its head), a commit or a merge request, and prints\n" +
			"it. Nothing is asked. A commit already queued or running is refused, and vora\n" +
			"says which scan. The repository is its full name or its id. --follow then follows\n" +
			"it as vora scans follow does, --fail-on included.",
		Example: "  vora scans start acme/api --ref main\n" +
			"  vora scans start acme/api --pr 166\n" +
			"  vora scans start acme/api --sha 30d3c2944898c9bb64c51ea4c2b1bc0a2598334f\n" +
			"  vora scans start acme/api --ref master --follow --fail-on high",
		Args: oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			targets := 0
			for _, set := range []bool{ref != "", sha != "", pr != ""} {
				if set {
					targets++
				}
			}
			if failOn != "" && !followIt {
				return usageError{errors.New("--fail-on needs --follow")}
			}
			if err := oneOf("severity", failOn, severities...); err != nil {
				return err
			}
			if targets != 1 {
				return usageError{errors.New("pass one of --ref, --sha or --pr")}
			}
			if sha != "" && !isSHA(sha) {
				return usageError{errors.New("--sha wants 40 hexadecimal characters")}
			}
			number := 0
			if pr != "" {
				var err error
				if number, err = strconv.Atoi(pr); err != nil || number < 1 {
					return usageError{errors.New("--pr wants a merge request number")}
				}
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "start scans"
			repo, err := a.repository(ctx, tr, args[0])
			if err != nil {
				return err
			}
			s, raw, err := tr.StartScan(ctx, api.StartScan{RepositoryID: repo.ID, Ref: ref, SHA: sha, PullRequest: number})
			if err != nil {
				return err
			}
			switch {
			case a.flags.json && followIt:
				if err := a.jsonLine(raw); err != nil {
					return err
				}
			case a.flags.json:
				return a.printJSON(raw)
			default:
				on := s.Target()
				if ref == "" && pr == "" {
					on = "commit " + on
				}
				apart := ""
				if s.Scope != "" {
					apart = " (" + keptApart(s.Scope) + ")"
				}
				a.out("Started scan %s of %s on %s%s.", shortID(s.ID), render.Safe(s.Repository.FullName), render.Safe(on), apart)
			}
			if !followIt {
				a.progress("Watch it: vora scans follow %s", render.Safe(s.ID))
				return nil
			}
			return a.followScan(ctx, tr, s.ID, failOn)
		},
	}
	c.Flags().StringVar(&ref, "ref", "", "scan this branch's head")
	c.Flags().StringVar(&sha, "sha", "", "scan this commit (40 hexadecimal characters)")
	c.Flags().StringVar(&pr, "pr", "", "scan this merge request (its number)")
	c.Flags().BoolVar(&followIt, "follow", false, "then follow it until it ends")
	c.Flags().StringVar(&failOn, "fail-on", "", "with --follow: exit 4 if open findings this severe or worse are left")
	return c
}

// isSHA reports whether s is a commit's id as the API takes it.
func isSHA(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 20
}

// keptApart says a scan's findings are kept apart from the repository's,
// and for what; "" when they aren't.
func keptApart(scope string) string {
	if scope == "" {
		return ""
	}
	return "kept apart: " + render.Safe(scope)
}
