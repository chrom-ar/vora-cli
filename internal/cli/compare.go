package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
)

func newScansCompareCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "compare <id|url>",
		Short: "What a branch's or a commit's scan fixed, left and brought",
		Long: "Compares a finished scan of a branch or a commit with the repository's\n" +
			"findings that still need action: those it fixed, those in files it didn't review (so\n" +
			"nothing is known), those that remain, and the new ones, worst first.",
		Example: "  vora scans compare b7a1c0de\n  vora scans compare b7a1c0de --json",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := a.scanRef(args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read findings"
			c, err := tr.Compare(ctx, id)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(c.Raw)
			}
			a.printComparison(c)
			return nil
		},
	}
}

func (a *app) printComparison(c *api.Comparison) {
	notReviewed := ""
	if c.Counts.NotReviewed != nil {
		notReviewed = fmt.Sprintf(" %d not reviewed,", *c.Counts.NotReviewed)
	}
	a.out("%s: %d fixed,%s %d remaining, %d new.", scanTitle(&c.Scan), c.Counts.Fixed, notReviewed, c.Counts.Remaining, c.Counts.New)
	if c.Counts.NotReviewed == nil {
		a.out("This Vora doesn't say which files the scan didn't review, so some of those fixed may not be.")
	}
	remaining := make([]api.Finding, len(c.Remaining))
	for i, r := range c.Remaining {
		remaining[i] = r.Finding
	}
	for _, section := range []struct {
		name     string
		findings []api.Finding
	}{{"Fixed", c.Fixed}, {"Not reviewed", c.NotReviewed}, {"Remaining", remaining}, {"New", c.New}} {
		if section.name == "Not reviewed" && c.Counts.NotReviewed == nil {
			continue
		}
		a.out("")
		a.out("%s", section.name)
		if len(section.findings) == 0 {
			a.out("  none")
			continue
		}
		a.out("%s", strings.TrimRight(findingTable(section.findings), "\n"))
	}
	if c.Truncated {
		a.out("")
		a.out("Lists stop at 500; counts are exact.")
	}
}
