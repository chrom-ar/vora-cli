package cli

import (
	"github.com/chrom-ar/vora-cli/internal/render"
	"github.com/spf13/cobra"
)

func newWorkspacesCmd(a *app) *cobra.Command {
	return group("workspaces", "Your workspaces in an organization", "  vora workspaces list", newWorkspacesListCmd(a))
}

func newWorkspacesListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "The workspaces of an organization you're a member of",
		Example: "  vora workspaces list --org acme\n  vora workspaces list --json",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, org, err := a.inOrg(cmd.Context())
			if err != nil {
				return err
			}
			ws, raw, err := c.Workspaces(cmd.Context(), org)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			if len(ws) == 0 {
				a.out("%s has no workspaces you're a member of.", render.Safe(org))
				return nil
			}
			rows := make([][]string, 0, len(ws))
			for _, w := range ws {
				rows = append(rows, []string{w.Slug, w.Name})
			}
			a.out("%s", render.Table([]string{"SLUG", "NAME"}, rows))
			return nil
		},
	}
}
