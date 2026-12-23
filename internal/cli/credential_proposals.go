package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

func newCredentialsProposalsCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "proposals",
		Short: "Ways to check a credential that wait for a person, and the dismissed ones",
		Long: "Lists the proposals pending and dismissed, newest first. CITED AT is the\n" +
			"place the proposer named: Vora didn't verify it.",
		Example: "  vora credentials proposals\n  vora credentials proposals --json",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			a.forbidden = "read settings"
			ps, raw, err := tr.CredentialProposals(cmd.Context())
			switch {
			case err != nil:
				return err
			case a.flags.json:
				return a.printJSON(raw)
			case len(ps) == 0:
				a.out("No proposals.")
				return nil
			}
			rows := make([][]string, 0, len(ps))
			for _, p := range ps {
				cited := "-"
				if p.FilePath != "" {
					cited = fmt.Sprintf("%s:%d", p.FilePath, p.Line)
				}
				rows = append(rows, []string{shortID(p.ID), p.State, render.Clip(p.Name, 40), cmp.Or(p.URL, p.Domain, "-"), cmp.Or(p.Header, "-"),
					cmp.Or(p.ProposedBy, "a scan"), shortID(p.FindingID), cited})
			}
			a.out("%s", trimTable(render.Table([]string{"PROPOSAL", "STATE", "NAME", "ADDRESS", "HEADER", "BY", "FINDING", "CITED AT"}, rows)))
			return nil
		},
	}
}

func newCredentialsProposeCmd(a *app) *cobra.Command {
	var name, address, header, at string
	c := &cobra.Command{
		Use:   "propose <finding>",
		Short: "Say how to check a finding's credential; a person decides",
		Long: "Proposes an address that tells whether a leaked credential still works, for\n" +
			"a service Vora doesn't know. Nothing is asked until a person accepts that\n" +
			"address; when one already did, Vora asks it at once. The address only reads,\n" +
			"is https, and refuses a wrong credential. Never give the credential itself:\n" +
			"Vora takes it from the code.",
		Example: "  vora credentials propose 3f1c9a52 --name Ledgerly --address https://api.ledgerly.example/v1/me \\\n" +
			"    --header x-api-key --at lib/ledger/client.ex:14",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 {
				return usageError{errors.New("propose takes one finding; quote values with spaces")}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := notEmpty(cmd, "name", "address", "header", "at"); err != nil {
				return err
			}
			if name == "" || address == "" || at == "" {
				return usageError{errors.New("propose needs --name, --address and --at")}
			}
			if strings.ContainsFunc(header, notInHeaderName) {
				return usageError{errors.New("--header takes only the header's name, never its value")}
			}
			path, line, end, err := parseAnchor(at)
			if err != nil || end != line {
				return usageError{errors.New("--at takes one line: path:line")}
			}
			body := map[string]any{"name": name, "url": address, "file_path": path, "line": line}
			if header != "" {
				body["header"] = header
			}
			return a.onFinding(cmd, args[0], "read findings", func(ctx context.Context, tr *api.Tenant, id string) error {
				p, raw, err := tr.ProposeCredentialCheck(ctx, id, body)
				if err != nil {
					return err
				}
				if a.flags.json {
					return a.printJSON(raw)
				}
				a.out("%s", proposedText(p))
				return nil
			})
		},
	}
	c.Flags().StringVar(&name, "name", "", "the service's name")
	c.Flags().StringVar(&address, "address", "", "the https address to ask, without a port or a query")
	c.Flags().StringVar(&header, "header", "", "the name of the header that carries the credential, never its value")
	c.Flags().StringVar(&at, "at", "", "where the code names that address, as path:line")
	return c
}

func notInHeaderName(r rune) bool {
	return r != '-' && (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
}

// proposedText is what became of a proposal: Vora keeps the one filed
// before for the same address, decided or not.
func proposedText(p *api.CredentialProposal) string {
	domain := render.Safe(p.Domain)
	switch p.State {
	case "accepted":
		return domain + " was already accepted: Vora asks it about this finding without another decision."
	case "dismissed":
		return fmt.Sprintf("A proposal for %s was dismissed before. To put it back: vora credentials restore %s", domain, shortID(p.ID))
	}
	return fmt.Sprintf("Proposed %s: ask %s. A person decides: vora credentials proposals", shortID(p.ID), domain)
}

func newCredentialsAcceptCmd(a *app) *cobra.Command {
	var domain string
	c := &cobra.Command{
		Use:   "accept <proposal>",
		Short: "Accept a proposal: Vora sends leaked credentials there. Asks first unless --yes",
		Long: "Accepts a proposal. Within seconds Vora sends the leaked credentials it's\n" +
			"about to that address, to see whether they still work, and does the same\n" +
			"with the ones it finds later: read the address first. For a service Vora\n" +
			"doesn't know, type its domain with --domain.",
		Example: "  vora credentials accept 2e3f4a5b\n  vora credentials accept 2e3f4a5b --domain api.ledgerly.example",
		Args:    oneProposal,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := notEmpty(cmd, "domain"); err != nil {
				return err
			}
			if !a.flags.yes && !a.env.StdinIsTerminal {
				return usageError{errors.New("accept needs --yes when it can't ask")}
			}
			return a.onProposal(cmd, args[0], "pending", func(ctx context.Context, tr *api.Tenant, p *api.CredentialProposal) error {
				typed := strings.TrimSpace(domain)
				if cmp.Or(p.URL, p.Domain) == "" {
					return errors.New("that proposal has no address to show: it can't be accepted")
				}
				if typed != "" && !strings.EqualFold(typed, p.Domain) {
					return usageError{fmt.Errorf("%s isn't the domain of that address: read it in vora credentials proposals", render.Safe(typed))}
				}
				if p.Kind == "custom" && typed == "" {
					return usageError{errors.New("this service is new to Vora: read its address in vora credentials proposals, then give its domain with --domain")}
				}
				if !a.flags.yes && !confirm(a.env.Stdin, a.env.Stderr, acceptQuestion(p)) {
					fmt.Fprintln(a.env.Stderr, "Not accepted.")
					return nil
				}
				if a.flags.yes && !a.flags.json {
					a.progress("Accepting %s", destination(p))
				}
				h, raw, err := tr.AcceptCredentialProposal(ctx, p.ID, typed)
				if err != nil {
					if !a.flags.json {
						a.progress("%s", afterRefusal(err))
					}
					return err
				}
				if a.flags.json {
					return a.printJSON(raw)
				}
				a.out("Accepted: Vora asks %s about the leaked credentials now.", render.Safe(h.URL))
				a.progress("The answer shows in: vora findings show %s", shortID(p.FindingID))
				return nil
			})
		},
	}
	c.Flags().StringVar(&domain, "domain", "", "the domain of the address, typed by you, for a service Vora doesn't know")
	return c
}

// afterRefusal is what became of a proposal whose accept failed.
func afterRefusal(err error) string {
	switch errCode(err) {
	case "domain_mismatch", "proves_nothing", "unreachable", "full":
		return "The proposal still waits."
	case "network":
		return "Vora may have accepted it: check vora credentials"
	}
	if e := apiErrOf(err); e != nil && e.Status >= http.StatusInternalServerError {
		return "Vora may have accepted it: check vora credentials"
	}
	return "Not accepted."
}

// destination is where a proposal's credentials go: the address, and the
// header that carries them.
func destination(p *api.CredentialProposal) string {
	where := cmp.Or(p.URL, p.Domain)
	header := p.Header
	if header == "" && p.Kind == "custom" {
		header = "authorization"
	}
	if header != "" {
		where += ", in the header " + header
	}
	return render.Safe(where)
}

func acceptQuestion(p *api.CredentialProposal) string {
	return fmt.Sprintf("Vora will send leaked credentials, these and later ones, to\n  %s\nThe proposal calls it %q. Accept?", destination(p), render.Safe(p.Name))
}

func newCredentialsDismissCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "dismiss <proposal>",
		Short:   "Turn a proposal down; that service isn't proposed again",
		Example: "  vora credentials dismiss 2e3f4a5b",
		Args:    oneProposal,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.decideProposal(cmd, args[0], "pending", (*api.Tenant).DismissCredentialProposal, "Proposal %s dismissed: %s isn't proposed again.")
		},
	}
}

func newCredentialsRestoreCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "restore <proposal>",
		Short:   "Put a dismissed proposal back to wait for a decision",
		Example: "  vora credentials restore 2e3f4a5b",
		Args:    oneProposal,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.decideProposal(cmd, args[0], "dismissed", (*api.Tenant).RestoreCredentialProposal, "Proposal %s waits again: %s")
		},
	}
}

func (a *app) decideProposal(cmd *cobra.Command, ref, from string,
	send func(*api.Tenant, context.Context, string) (*api.CredentialProposal, []byte, error), said string,
) error {
	return a.onProposal(cmd, ref, from, func(ctx context.Context, tr *api.Tenant, p *api.CredentialProposal) error {
		p, raw, err := send(tr, ctx, p.ID)
		if err != nil {
			return err
		}
		if a.flags.json {
			return a.printJSON(raw)
		}
		a.out(said, shortID(p.ID), render.Safe(p.Name))
		return nil
	})
}

func oneProposal(_ *cobra.Command, args []string) error {
	if len(args) != 1 || len(args[0]) < 8 {
		return usageError{errors.New("this takes one proposal, by its id or its first eight or more characters")}
	}
	return nil
}

// onProposal runs do with the proposal whose id ref starts, when its state
// is the one that can change.
func (a *app) onProposal(cmd *cobra.Command, ref, state string, do func(ctx context.Context, tr *api.Tenant, p *api.CredentialProposal) error) error {
	ctx := cmd.Context()
	tr, err := a.inWorkspace(ctx)
	if err != nil {
		return err
	}
	a.forbidden = "read settings"
	ps, _, err := tr.CredentialProposals(ctx)
	if err != nil {
		return err
	}
	ps = slices.DeleteFunc(ps, func(p api.CredentialProposal) bool { return !strings.HasPrefix(p.ID, strings.ToLower(ref)) })
	switch {
	case len(ps) == 0:
		return notFoundError{fmt.Errorf("no proposal %s in this workspace: run vora credentials proposals", render.Safe(ref))}
	case len(ps) > 1:
		return usageError{fmt.Errorf("%s starts several proposals: give more of its id, from vora credentials proposals --json", render.Safe(ref))}
	case ps[0].State != state && state == "pending":
		return fmt.Errorf("proposal %s is %s: run vora credentials restore %[1]s first", shortID(ps[0].ID), render.Safe(ps[0].State))
	case ps[0].State != state:
		return fmt.Errorf("proposal %s is already %s", shortID(ps[0].ID), render.Safe(ps[0].State))
	}
	a.forbidden = "change where credentials are checked"
	return do(ctx, tr, &ps[0])
}
