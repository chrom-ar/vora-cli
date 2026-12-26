package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

func newDomainsCmd(a *app) *cobra.Command {
	c := &cobra.Command{
		Use:   "domains",
		Short: "The email domains that sign in through your identity provider",
		Long: "Shows the organization's email domains, and the TXT record to publish for each\n" +
			"one not verified yet. Every address at a verified domain signs in through the\n" +
			"organization's identity provider.",
		Example: "  vora orgs domains\n  vora orgs domains add example.com\n  vora orgs domains check example.com",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageError{fmt.Errorf("unknown action %q for domains: run vora orgs domains --help", args[0])}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, org, err := a.inOrg(cmd.Context())
			if err != nil {
				return err
			}
			domains, raw, err := c.Domains(cmd.Context(), org)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.printDomains(domains)
			return nil
		},
	}
	c.AddCommand(newDomainsAddCmd(a), newDomainsCheckCmd(a), newDomainsRemoveCmd(a))
	return c
}

func (a *app) printDomains(domains []api.Domain) {
	if len(domains) == 0 {
		a.out("No domains yet: vora orgs domains add <domain>")
		return
	}
	rows := make([][]string, 0, len(domains))
	for _, d := range domains {
		verified := "no"
		if d.VerifiedAt != "" {
			verified = render.Time(d.VerifiedAt, a.loc(), "2 Jan 2006")
		}
		rows = append(rows, []string{d.Name, verified})
	}
	a.out("%s", trimTable(render.Table([]string{"DOMAIN", "VERIFIED"}, rows)))
	for _, d := range domains {
		if d.VerifiedAt == "" {
			a.out("")
			a.recordToPublish(&d)
		}
	}
}

func (a *app) recordToPublish(d *api.Domain) {
	a.out("Publish this %s record, then run: vora orgs domains check %s", render.Safe(d.Record.Type), render.Safe(d.Name))
	a.out("  %s  %s", render.Safe(d.Record.Name), render.Safe(d.Record.Value))
}

func newDomainsAddCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "add <domain>",
		Short:   "Add a domain, and see the record that proves it's yours",
		Long:    "Adds an email domain. Nothing changes for its addresses until you publish the\nrecord it prints and vora orgs domains check finds it.",
		Example: "  vora orgs domains add example.com",
		Args:    oneDomain,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, org, err := a.inOrg(cmd.Context())
			if err != nil {
				return err
			}
			d, raw, err := c.AddDomain(cmd.Context(), org, args[0])
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.out("Added %s.", render.Safe(d.Name))
			a.recordToPublish(d)
			return nil
		},
	}
}

func newDomainsCheckCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "check <domain>",
		Short: "Look for a domain's record now, and verify it",
		Long: "Looks for the domain's TXT record. Once found, every address at that domain\n" +
			"signs in through the organization's identity provider. A new record can take\n" +
			"minutes, sometimes hours, to appear. The domain is its name or its id.",
		Example: "  vora orgs domains check example.com",
		Args:    oneDomain,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.onDomain(cmd.Context(), args[0], func(c *api.Client, org string, d *api.Domain) error {
				d, raw, err := c.CheckDomain(cmd.Context(), org, d.ID)
				if err != nil {
					return err
				}
				if a.flags.json {
					return a.printJSON(raw)
				}
				a.out("%s is verified: its addresses sign in through your identity provider.", render.Safe(d.Name))
				return nil
			})
		},
	}
}

func newDomainsRemoveCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "remove <domain>",
		Short:   "Remove a domain. Asks first unless --yes",
		Long:    "Removes a domain: its addresses stop signing in through the organization's\nidentity provider. The domain is its name or its id.",
		Example: "  vora orgs domains remove example.com\n  vora orgs domains remove example.com --yes",
		Args:    oneDomain,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.flags.yes && !a.env.StdinIsTerminal {
				return usageError{errors.New("remove needs --yes when it can't ask")}
			}
			return a.onDomain(cmd.Context(), args[0], func(c *api.Client, org string, d *api.Domain) error {
				question := fmt.Sprintf("Remove %s?", render.Safe(d.Name))
				if d.VerifiedAt != "" {
					question = "Its addresses will stop signing in through your identity provider. " + question
				}
				if !a.flags.yes && !confirm(a.env.Stdin, a.env.Stderr, question) {
					fmt.Fprintln(a.env.Stderr, "Not removed.")
					return nil
				}
				if err := c.RemoveDomain(cmd.Context(), org, d.ID); err != nil {
					return err
				}
				if !a.flags.json {
					a.out("Removed %s.", render.Safe(d.Name))
				}
				return nil
			})
		},
	}
}

func oneDomain(_ *cobra.Command, args []string) error {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return usageError{errors.New("this takes one domain, like example.com")}
	}
	return nil
}

// onDomain runs do with the domain ref names: its id, else its name.
func (a *app) onDomain(ctx context.Context, ref string, do func(c *api.Client, org string, d *api.Domain) error) error {
	c, org, err := a.inOrg(ctx)
	if err != nil {
		return err
	}
	domains, _, err := c.Domains(ctx, org)
	if err != nil {
		return err
	}
	for i, d := range domains {
		if d.ID == ref || strings.EqualFold(d.Name, ref) {
			return do(c, org, &domains[i])
		}
	}
	return notFoundError{fmt.Errorf("no domain %s in this organization: run vora orgs domains", render.Safe(ref))}
}
