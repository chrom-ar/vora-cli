package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/chrom-ar/vora-cli/internal/auth"
	"github.com/chrom-ar/vora-cli/internal/render"
	"github.com/spf13/cobra"
)

func newUseCmd(a *app) *cobra.Command {
	var clear bool
	c := &cobra.Command{
		Use:   "use [<org>[/<workspace>]]",
		Short: "Set the organization and workspace commands use by default",
		Long: "Set the organization and workspace that commands use on this Vora when --org, --workspace,\n" +
			"VORA_ORG and VORA_WORKSPACE don't say. Without an argument, show it.",
		Example: "  vora use acme/api\n  vora use acme\n  vora use\n  vora use --clear",
		Args:    argsBetween(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.resolve()
			if err != nil {
				return err
			}
			cfg, _, err := a.config()
			if err != nil {
				return err
			}
			if clear {
				if len(args) > 0 {
					return usageError{errors.New("--clear takes no argument")}
				}
				delete(cfg.Defaults, s.url)
				if err := cfg.Save(a.configPath()); err != nil {
					return err
				}
				a.out("No default on %s.", s.url)
				return nil
			}
			if len(args) == 0 {
				d, ok := cfg.Defaults[s.url]
				if !ok {
					a.out("No default on %s.", s.url)
					a.progress("Set one with: vora use <org>[/<workspace>]")
					return nil
				}
				a.out("%s", render.Safe(defaultText(d)))
				return nil
			}
			d, err := parseTarget(args[0])
			if err != nil {
				return err
			}
			// Both are checked against Vora before anything is stored.
			c, _, err := a.client()
			if err != nil {
				return err
			}
			if _, _, err := c.Org(cmd.Context(), d.Org); err != nil {
				return err
			}
			if d.Workspace != "" {
				if _, _, err := c.Workspace(cmd.Context(), d.Org, d.Workspace); err != nil {
					return err
				}
			}
			if cfg.Defaults == nil {
				cfg.Defaults = map[string]auth.Default{}
			}
			cfg.Defaults[s.url] = d
			if err := cfg.Save(a.configPath()); err != nil {
				return err
			}
			a.out("Commands on %s now use %s.", s.url, render.Safe(defaultText(d)))
			a.progress("--org, --workspace, VORA_ORG and VORA_WORKSPACE still win.")
			return nil
		},
	}
	c.Flags().BoolVar(&clear, "clear", false, "forget the default")
	return c
}

// parseTarget reads <org> or <org>/<workspace>: two slugs, the second optional.
func parseTarget(arg string) (auth.Default, error) {
	org, workspace, slashed := strings.Cut(strings.TrimSpace(arg), "/")
	if org == "" || strings.Contains(workspace, "/") || slashed && workspace == "" {
		return auth.Default{}, usageError{fmt.Errorf("%q: expected <org> or <org>/<workspace>", arg)}
	}
	return auth.Default{Org: org, Workspace: workspace}, nil
}
