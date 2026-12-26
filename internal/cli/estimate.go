package cli

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

// countEvery is how often Vora is asked again while it counts the files:
// nothing pushes an estimate.
const countEvery = 3 * time.Second

func newScansEstimateCmd(a *app) *cobra.Command {
	var timeout time.Duration
	c := &cobra.Command{
		Use:   "estimate <repository>",
		Short: "What a full scan of the default branch would take",
		Long: "Says how many files a full scan of the repository's default branch would\n" +
			"review, about what it would cost and how long it would take. It starts no scan.\n" +
			"The numbers are estimates, not limits.",
		Example: "  vora scans estimate acme/api\n  vora scans estimate acme/api --json",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkTimeout(true, timeout); err != nil {
				return err
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			repo, err := a.repositoryFor(ctx, tr, args[0], "estimate scans")
			if err != nil {
				return err
			}
			e, raw, err := a.estimate(ctx, tr, repo.ID, timeout)
			if e == nil {
				return err
			}
			if a.flags.json {
				if err := a.printJSON(raw); err != nil {
					return err
				}
			}
			if err != nil {
				return err
			}
			if e.Status != "ready" {
				return verdictError{code: "estimate_failed", message: "Vora could not count the files: ask again."}
			}
			if !a.flags.json {
				a.out("A full scan of %s at %s: %s.", render.Safe(cmp.Or(repo.FullName, repo.ID)), render.Safe(e.HeadSHA[:min(len(e.HeadSHA), 12)]), estimateText(e))
				if e.Files > 0 {
					a.out("An estimate, not a limit.")
				}
			}
			return nil
		},
	}
	c.Flags().DurationVar(&timeout, "timeout", 2*time.Minute, "how long to wait while Vora counts the files")
	return c
}

// estimate asks until Vora has counted the files, or it has waited timeout:
// then it returns Vora's last answer and a timeout.
func (a *app) estimate(ctx context.Context, tr *api.Tenant, repositoryID string, timeout time.Duration) (*api.Estimate, []byte, error) {
	for waited := time.Duration(0); ; {
		e, raw, err := tr.Estimate(ctx, repositoryID)
		if err != nil || e.Status != "counting" {
			return e, raw, err
		}
		if waited >= timeout {
			return e, raw, waitTimeout("still counting the files", timeout)
		}
		if waited == 0 {
			a.progress("Vora is counting the files…")
		}
		pause := min(countEvery, timeout-waited)
		if err := a.env.Sleep(ctx, pause); err != nil {
			return nil, nil, err
		}
		waited += pause
	}
}

func estimateText(e *api.Estimate) string {
	if e.Files == 0 {
		return "there is nothing to review"
	}
	batches := fmt.Sprintf("%d batches", e.Batches)
	if e.Batches == 1 {
		batches = "1 batch"
	}
	cost := fmt.Sprintf("about $%.2f", e.CostUSD)
	if e.CostUSD < 0.01 {
		cost = "less than $0.01"
	}
	return fmt.Sprintf("%s in %s, %s and %s", plural(e.Files, "file"), batches, cost, minutesText(e.Seconds))
}

// minutesText is seconds rounded up to minutes: "6 minutes", "2 h 2 min".
func minutesText(seconds int) string {
	minutes := max(1, (seconds+59)/60)
	if minutes < 60 {
		return plural(minutes, "minute")
	}
	return fmt.Sprintf("%d h %d min", minutes/60, minutes%60)
}
