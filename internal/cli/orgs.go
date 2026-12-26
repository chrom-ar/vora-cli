package cli

import (
	"github.com/chrom-ar/vora-cli/internal/render"
	"github.com/spf13/cobra"
)

func newOrgsCmd(a *app) *cobra.Command {
	return group("orgs", "Your organizations", "  vora orgs list\n  vora orgs domains", newOrgsListCmd(a), newDomainsCmd(a))
}

func newOrgsListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "Your organizations, and your role in each",
		Example: "  vora orgs list\n  vora orgs list --json",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, _, err := a.client()
			if err != nil {
				return err
			}
			orgs, raw, err := c.Orgs(cmd.Context())
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			if len(orgs) == 0 {
				a.out("You're in no organizations.")
				return nil
			}
			rows := make([][]string, 0, len(orgs))
			for _, o := range orgs {
				rows = append(rows, []string{o.Slug, o.Name, o.Role, o.Locale})
			}
			a.out("%s", render.Table([]string{"SLUG", "NAME", "ROLE", "LANGUAGE"}, rows))
			return nil
		},
	}
}
