package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

func newScansApproveCmd(a *app) *cobra.Command {
	var failOn string
	var followIt bool
	c := &cobra.Command{
		Use:   "approve <id|url>",
		Short: "Scan an outsider's pull request that waits. Asks first unless --yes",
		Long: "Approves the pull request a scan waits on, which comes from outside the project:\n" +
			"Vora scans it now, and its later pushes without asking again. The scan is one\n" +
			"from vora scans list --needs-approval; what it prints is the new scan.",
		Example: "  vora scans list --needs-approval\n" +
			"  vora scans approve 4b7d2e90\n" +
			"  vora scans approve 4b7d2e90 --yes --follow --fail-on high",
		Args: oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkFailOn(failOn, followIt); err != nil {
				return err
			}
			id, err := a.scanRef(args[0])
			if err != nil {
				return err
			}
			if !a.flags.yes && !a.env.StdinIsTerminal {
				return usageError{errors.New("approve needs --yes when it can't ask")}
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read findings"
			waiting, _, err := tr.Scan(ctx, id)
			if err != nil {
				return err
			}
			if ok, err := a.mayApprove(waiting); !ok {
				return err
			}
			a.forbidden = "approve pull requests"
			s, raw, err := tr.ApproveScan(ctx, waiting.ID)
			if err != nil {
				return err
			}
			return a.started(ctx, tr, s, raw, fmt.Sprintf("Approved %s. Started scan %s.", pullRequestOf(s), shortID(s.ID)), followIt, failOn)
		},
	}
	c.Flags().BoolVar(&followIt, "follow", false, "then follow the new scan until it ends")
	c.Flags().StringVar(&failOn, "fail-on", "", "with --follow: as in vora scans follow")
	return c
}

// mayApprove asks before approving, unless --yes; not ok without an error is
// a no. Only a skipped scan of a pull request can wait, and not only one that
// says needs_approval: its pull request may have moved to a newer commit and
// still wait. Vora has the last word.
func (a *app) mayApprove(s *api.Scan) (ok bool, err error) {
	if a.flags.yes {
		return true, nil
	}
	if s.Status != "skipped" || s.PullRequest == nil {
		return false, verdictError{code: "not_waiting", message: "that scan isn't waiting for approval: vora scans list --needs-approval"}
	}
	fmt.Fprintf(a.env.Stderr, "%s, from outside the project: %s\n", pullRequestOf(s), render.Safe(s.PullRequest.Title))
	if !confirm(a.env.Stdin, a.env.Stderr, "Vora scans it now, and its later pushes too. Approve?") {
		fmt.Fprintln(a.env.Stderr, "Not approved.")
		return false, nil
	}
	return true, nil
}

// pullRequestOf is "#167 of acme/api".
func pullRequestOf(s *api.Scan) string {
	return fmt.Sprintf("%s of %s", render.Safe(s.Target()), render.Safe(s.Repository.FullName))
}
