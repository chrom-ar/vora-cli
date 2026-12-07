package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

func newProverCmd(a *app) *cobra.Command {
	runs := group("runs", "The prover's runs", "  vora prover runs list\n  vora prover runs show <id>",
		newProverRunsListCmd(a), newProverRunsShowCmd(a))
	attempts := group("attempts", "The prover's attempts", "  vora prover attempts show <id>",
		newProverAttemptsShowCmd(a))
	return group("prover", "Vora's prover: its runs and attempts at proving findings",
		"  vora prover runs list\n  vora findings proof <id>", runs, attempts)
}

func newProverRunsListCmd(a *app) *cobra.Command {
	var limit int
	c := &cobra.Command{
		Use:     "list",
		Short:   "The prover's runs, newest first",
		Example: "  vora prover runs list\n  vora prover runs list --limit 100 --json",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("limit") && (limit < 1 || limit > 100) {
				return usageError{errors.New("--limit takes 1 to 100")}
			}
			tr, err := a.proverTenant(cmd.Context())
			if err != nil {
				return err
			}
			runs, err := tr.ProverRuns(cmd.Context(), limit)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(runs.Raw)
			}
			if len(runs.Runs) == 0 {
				a.out("No prover runs yet.")
				return nil
			}
			rows := make([][]string, 0, len(runs.Runs))
			for _, r := range runs.Runs {
				rows = append(rows, []string{shortID(r.ID), r.Status, r.Repository.FullName, shortID(r.HeadSHA),
					strconv.Itoa(r.ProvedCount), strconv.Itoa(r.RefutedCount), strconv.Itoa(r.InconclusiveCount), a.ago(r.StartedAt)})
			}
			a.out("%s", trimTable(render.Table([]string{"RUN", "STATUS", "REPOSITORY", "COMMIT", "PROVED", "REFUTED", "INCONCLUSIVE", "STARTED"}, rows)))
			return nil
		},
	}
	c.Flags().IntVar(&limit, "limit", 0, "how many, 1 to 100 (default 25)")
	return c
}

func newProverRunsShowCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "show <id>",
		Short:   "A prover run and each finding's latest attempt",
		Example: "  vora prover runs show 9d0e1f2a",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			tr, err := a.proverTenant(cmd.Context())
			if err != nil {
				return err
			}
			r, err := tr.ProverRun(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(r.Raw)
			}
			a.out("Run %s of %s at %s", shortID(r.ID), render.Safe(r.Repository.FullName), shortID(r.HeadSHA))
			a.fields([][2]string{
				{"Status", r.Status}, {"Scan", shortID(r.ScanID)},
				{"Results", fmt.Sprintf("%d proved, %d refuted, %d inconclusive", r.ProvedCount, r.RefutedCount, r.InconclusiveCount)},
				{"Started", a.when(r.StartedAt)}, {"Finished", a.when(r.CompletedAt)},
				{"Duration", millis(r.DurationMS)}, {"Cost", dollars(r.TotalCostUSD)}, {"URL", r.RunURL},
			})
			if len(r.Attempts) == 0 {
				return nil
			}
			rows := make([][]string, 0, len(r.Attempts))
			for _, at := range r.Attempts {
				rows = append(rows, []string{shortID(at.FindingID), strconv.Itoa(at.AttemptNumber), at.Status, at.Verdict()})
			}
			a.out("")
			a.out("%s", trimTable(render.Table([]string{"FINDING", "ATTEMPT", "STATUS", "CONCLUSION"}, rows)))
			return nil
		},
	}
}

func newProverAttemptsShowCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "show <id>",
		Short:   "One attempt at proving a finding",
		Example: "  vora prover attempts show 9d0e1f2a",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			tr, err := a.proverTenant(cmd.Context())
			if err != nil {
				return err
			}
			at, err := tr.ProverAttempt(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(at.Raw)
			}
			f := at.Finding
			place := f.FilePath
			if f.LineStart != nil {
				place = fmt.Sprintf("%s:%d", f.FilePath, *f.LineStart)
			}
			a.out("Attempt %d at %s: %s (%s)", at.AttemptNumber, shortID(f.ID), render.Safe(f.Title), render.Safe(place))
			a.fields([][2]string{
				{"Status", at.Status}, {"Conclusion", conclusion(*at)}, {"Fix", at.FixStatus},
				{"Proof", deref(at.PocDescription)}, {"Error", deref(at.ErrorText)},
				{"Started", a.when(at.StartedAt)}, {"Duration", millis(at.DurationMS)},
				{"Cost", dollars(at.CostUSD)}, {"URL", at.AttemptURL},
			})
			return nil
		},
	}
}

func newFindingsProofCmd(a *app) *cobra.Command {
	var wait bool
	var timeout time.Duration
	c := &cobra.Command{
		Use:   "proof <id|url>",
		Short: "A finding's latest attempt at being proved",
		Long: "Prints the prover's latest attempt at a finding. Exits 0 once it has a\n" +
			"conclusion (proved, refuted, inconclusive or needs review), and 1 while it runs,\n" +
			"when it ended without one, or when there is none. --wait waits for it to end.",
		Example: "  vora findings proof 3f1c9a52\n  vora findings proof 3f1c9a52 --wait --json",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkTimeout(wait, timeout); err != nil {
				return err
			}
			id, err := a.findingRef(args[0])
			if err != nil {
				return err
			}
			tr, err := a.proverTenant(cmd.Context())
			if err != nil {
				return err
			}
			if !wait {
				fp, err := tr.FindingProver(cmd.Context(), id)
				if err != nil {
					return err
				}
				return a.proofAnswer(fp, 0)
			}
			return a.waitAndAnswer(cmd.Context(), tr, id, 0, timeout)
		},
	}
	c.Flags().BoolVar(&wait, "wait", false, "wait until the attempt ends")
	c.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	return c
}

func newFindingsProveCmd(a *app) *cobra.Command {
	var wait bool
	var timeout time.Duration
	c := &cobra.Command{
		Use:   "prove <id|url>",
		Short: "Ask Vora's prover to prove a finding",
		Long: "Starts an attempt at proving a finding: the prover tries to exploit it in a\n" +
			"sandbox. Needs a write token. --wait waits for the attempt to end and prints it\n" +
			"as vora findings proof does, exit codes included.",
		Example: "  vora findings prove 3f1c9a52\n  vora findings prove 3f1c9a52 --wait --json",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkTimeout(wait, timeout); err != nil {
				return err
			}
			id, err := a.findingRef(args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			tr, err := a.proverTenant(ctx)
			if err != nil {
				return err
			}
			start, err := tr.StartProver(ctx, id)
			if err != nil {
				return err
			}
			switch {
			case wait:
				a.progress("Proving %s: attempt %d.", shortID(start.FindingID), start.AttemptNumber)
				return a.waitAndAnswer(ctx, tr, id, start.AttemptNumber, timeout)
			case a.flags.json:
				return a.printJSON(start.Raw)
			}
			a.out("Proving %s: attempt %d.", shortID(start.FindingID), start.AttemptNumber)
			a.out("%s", render.Safe(start.FindingURL))
			return nil
		},
	}
	c.Flags().BoolVar(&wait, "wait", false, "wait until the attempt ends")
	c.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	return c
}

// proverTenant is the workspace in use, for reading the prover.
func (a *app) proverTenant(ctx context.Context) (*api.Tenant, error) {
	tr, err := a.inWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	a.forbidden = "use the prover"
	return tr, nil
}

// waitAndAnswer waits for attempt number (0: the latest) and prints it.
func (a *app) waitAndAnswer(ctx context.Context, tr *api.Tenant, id string, number int, timeout time.Duration) error {
	fp, waitErr := a.waitProof(ctx, tr, id, number, timeout)
	if fp == nil {
		return waitErr
	}
	if err := a.proofAnswer(fp, number); waitErr == nil || err == nil {
		return err
	}
	return waitErr
}

// waitProof re-reads a finding's latest attempt every 10 s until attempt
// number (or any, with 0) has ended. Past timeout it returns the last
// answer and a timeout.
func (a *app) waitProof(ctx context.Context, tr *api.Tenant, id string, number int, timeout time.Duration) (*api.FindingProver, error) {
	deadline := a.env.Now().Add(timeout)
	for {
		fp, err := tr.FindingProver(ctx, id)
		if err != nil {
			return nil, err
		}
		at, queued := fp.LatestAttempt, fp.Queued(number)
		if queued == 0 && (at == nil || at.AttemptNumber >= number && at.Ended()) {
			return fp, nil
		}
		left := deadline.Sub(a.env.Now())
		if left <= 0 {
			n, status := queued, "queued"
			if queued == 0 && at != nil {
				n, status = at.AttemptNumber, render.Safe(at.Status)
			}
			return fp, verdictError{code: "timeout", message: fmt.Sprintf("attempt %d of %s still %s after %s", n, shortID(fp.Finding.ID), status, shortDuration(timeout))}
		}
		if err := a.env.Sleep(ctx, min(pollEvery, left)); err != nil {
			return nil, err
		}
	}
}

// proofAnswer prints a finding's latest attempt (or Vora's JSON) and
// returns the exit it means: nil once it has a conclusion. started is
// the attempt this run started (0: none): until the prover's queue takes
// it, Vora shows no attempt, and that means queued.
func (a *app) proofAnswer(fp *api.FindingProver, started int) error {
	id := shortID(fp.Finding.ID)
	at := fp.LatestAttempt
	var line string
	var err error
	switch {
	case fp.Queued(started) > 0:
		line = fmt.Sprintf("%s attempt %d: queued.", id, fp.Queued(started))
		err = verdictError{code: "in_progress", message: line, told: true}
	case at == nil:
		line = fmt.Sprintf("%s has never been proved: vora findings prove %s", id, id)
		err = verdictError{code: "not_proved", message: line, told: true}
	case !at.Ended():
		line = fmt.Sprintf("%s attempt %d: %s.", id, at.AttemptNumber, render.Safe(at.Status))
		err = verdictError{code: "in_progress", message: line, told: true}
	case at.Verdict() == "unknown" || at.Verdict() == "":
		line = fmt.Sprintf("%s attempt %d: %s, no conclusion.", id, at.AttemptNumber, render.Safe(at.Status))
		err = verdictError{code: "failed", message: line, told: true}
	default:
		line = fmt.Sprintf("%s attempt %d: %s (%s)", id, at.AttemptNumber, conclusion(*at), render.Safe(at.Status))
		if d := millis(at.DurationMS); d != "" {
			line += ", " + d
		}
		line += "."
	}
	if a.flags.json {
		if perr := a.printJSON(fp.Raw); perr != nil {
			return perr
		}
		return err
	}
	a.out("%s", line)
	if at != nil && err == nil {
		a.out("Attempt %s, run %s.", shortID(at.ID), shortID(at.ProverRunID))
	}
	return err
}

// conclusion is an attempt's conclusion, saying when it was set by hand.
func conclusion(at api.ProverAttempt) string {
	c := render.Safe(at.Verdict())
	if at.ManualConclusion != nil && *at.ManualConclusion != "" {
		c += ", set by hand"
	}
	return c
}

// fields prints label-value lines, leaving out empty values; values are
// made safe, and one of several lines keeps them, indented.
func (a *app) fields(lines [][2]string) {
	for _, line := range lines {
		if line[1] == "" {
			continue
		}
		for i, l := range strings.Split(render.SafeText(line[1]), "\n") {
			label := line[0]
			if i > 0 {
				label = ""
			}
			a.out("%-12s %s", label, l)
		}
	}
}

func (a *app) ago(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return render.Ago(t.Format(time.RFC3339Nano), a.env.Now())
}

func (a *app) when(t *time.Time) string {
	if t == nil {
		return ""
	}
	return render.Time(t.Format(time.RFC3339Nano), a.loc(), "2 Jan 2006 15:04")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// millis is a duration in milliseconds, rounded to the second: 4m5s.
func millis(ms *int64) string {
	if ms == nil {
		return ""
	}
	return shortDuration((time.Duration(*ms) * time.Millisecond).Round(time.Second))
}

func dollars(usd *float64) string {
	if usd == nil {
		return ""
	}
	return fmt.Sprintf("US$%.2f", *usd)
}

func trimTable(t string) string {
	for len(t) > 0 && t[len(t)-1] == '\n' {
		t = t[:len(t)-1]
	}
	return t
}
