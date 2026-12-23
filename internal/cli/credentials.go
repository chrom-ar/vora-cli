package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

// credentialText is what a service answered about a leaked credential.
func (a *app) credentialText(c *api.CredentialCheck) string {
	if c == nil {
		return ""
	}
	reasons := map[string]string{
		"not_found":   "no credential Vora may try on those lines",
		"several":     "several credentials on those lines",
		"unreadable":  "the commit could not be read",
		"incomplete":  "more credentials there than Vora tries",
		"unreachable": "the service could not be reached",
		"unclear":     "the service's answer wasn't clear",
	}
	states := map[string]string{
		"active": "still works", "revoked": "revoked or expired", "refused": "no address recognized it", "unknown": "not known",
	}
	text := cmp.Or(states[c.State], c.State)
	if c.Reason != "" {
		text += ": " + cmp.Or(reasons[c.Reason], c.Reason)
	}
	if len(c.Hosts) > 0 && c.State != "refused" {
		text += " at " + strings.Join(c.Hosts, ", ")
	}
	when := "checked " + render.Time(c.CheckedAt, a.loc(), "2 Jan 2006 15:04")
	if c.Pending {
		when += "; marked rotated since then"
	}
	return text + " (" + when + ")"
}

func newCredentialsCmd(a *app) *cobra.Command {
	c := &cobra.Command{
		Use:   "credentials",
		Short: "Where Vora asks whether a leaked credential still works",
		Long: "Shows the addresses Vora may ask whether a leaked credential still works,\n" +
			"the branches it checks besides the default one, and how many proposals wait\n" +
			"for a person. What it found out is in findings show, on the Credential line.",
		Example: "  vora credentials\n  vora credentials add https://gitlab.example.com\n  vora credentials proposals",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageError{fmt.Errorf("unknown action %q for credentials: run vora credentials --help", args[0])}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read settings"
			return a.showCredentials(ctx, tr)
		},
	}
	c.AddCommand(newCredentialsAddCmd(a), newCredentialsEditCmd(a), newCredentialsRemoveCmd(a), newCredentialsBranchesCmd(a),
		newCredentialsProposalsCmd(a), newCredentialsProposeCmd(a), newCredentialsAcceptCmd(a), newCredentialsDismissCmd(a), newCredentialsRestoreCmd(a))
	return c
}

func (a *app) showCredentials(ctx context.Context, tr *api.Tenant) error {
	hosts, rawHosts, err := tr.CredentialHosts(ctx)
	if err != nil {
		return err
	}
	branches, rawBranches, err := tr.CredentialBranches(ctx)
	if err != nil {
		return err
	}
	proposals, rawProposals, err := tr.CredentialProposals(ctx)
	if err != nil {
		return err
	}
	if a.flags.json {
		return a.printCredentials(rawHosts, rawBranches, rawProposals)
	}
	if len(hosts) == 0 {
		a.out("No addresses yet: vora credentials add <url>")
	} else {
		rows := make([][]string, 0, len(hosts))
		for _, h := range hosts {
			rows = append(rows, []string{h.ID, h.Kind, cmp.Or(render.Clip(h.Name, 40), "-"), cmp.Or(h.Prefix, "-"), h.URL})
		}
		a.out("%s", trimTable(render.Table([]string{"ADDRESS", "KIND", "NAME", "PREFIX", "URL"}, rows)))
	}
	waiting := 0
	for _, p := range proposals {
		if p.State == "pending" {
			waiting++
		}
	}
	waits := "none waiting"
	if waiting > 0 {
		waits = fmt.Sprintf("%d waiting: vora credentials proposals", waiting)
	}
	a.out("")
	a.fields([][2]string{{"Branches", strings.Join(append([]string{"the default one"}, branches...), ", ")}, {"Proposals", waits}})
	return nil
}

func (a *app) printCredentials(rawHosts, rawBranches, rawProposals []byte) error {
	hosts, err := api.Items(rawHosts)
	if err != nil {
		return err
	}
	proposals, err := api.Items(rawProposals)
	if err != nil {
		return err
	}
	all := map[string]json.RawMessage{}
	if err := json.Unmarshal(rawBranches, &all); err != nil {
		return err
	}
	return a.printRaw(map[string]any{"hosts": hosts, "branches": all["branches"], "proposals": proposals})
}

func newCredentialsAddCmd(a *app) *cobra.Command {
	var prefix string
	c := &cobra.Command{
		Use:   "add <url>",
		Short: "Let Vora ask your own GitLab about leaked tokens",
		Long: "Adds a self-managed GitLab: its https address, reachable from the internet.\n" +
			"Vora sends it the leaked tokens it finds, to see whether they still work.",
		Example: "  vora credentials add https://gitlab.example.com\n  vora credentials add https://gitlab.example.com --prefix acme-",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
				return usageError{errors.New("add takes the address of a GitLab")}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := notEmpty(cmd, "prefix"); err != nil {
				return err
			}
			body := map[string]any{"url": args[0]}
			if prefix != "" {
				body["prefix"] = prefix
			}
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			a.forbidden = "change where credentials are checked"
			h, raw, err := tr.AddCredentialHost(cmd.Context(), body)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.out("Added %s: %s", render.Safe(h.ID), hostText(h))
			a.progress("The next scan or weekly recheck asks there.")
			return nil
		},
	}
	c.Flags().StringVar(&prefix, "prefix", "", "the prefix of its tokens, when it isn't glpat-")
	return c
}

func hostText(h *api.CredentialHost) string {
	text := h.URL
	if h.Prefix != "" {
		text += ", prefix " + h.Prefix
	}
	return render.Safe(text)
}

func newCredentialsEditCmd(a *app) *cobra.Command {
	var address, prefix string
	c := &cobra.Command{
		Use:   "edit <address>",
		Short: "Change a GitLab's address or token prefix",
		Long: "Changes a GitLab named by its id or URL. --address is its new address; --url\n" +
			"is the Vora to use, as everywhere.",
		Example: "  vora credentials edit https://gitlab.example.com --prefix acme-\n  vora credentials edit CredHostAcme --prefix none",
		Args:    oneAddress,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := notEmpty(cmd, "address", "prefix"); err != nil {
				return err
			}
			body := map[string]any{}
			if address != "" {
				body["url"] = address
			}
			switch prefix {
			case "":
			case "none":
				body["prefix"] = nil
			default:
				body["prefix"] = prefix
			}
			if len(body) == 0 {
				return usageError{errors.New("edit needs at least one of --address, --prefix")}
			}
			return a.onAddress(cmd, args[0], func(ctx context.Context, tr *api.Tenant, h *api.CredentialHost) error {
				if h.Kind != "gitlab" {
					return usageError{errors.New("only a GitLab address can change: remove it instead")}
				}
				h, raw, err := tr.UpdateCredentialHost(ctx, h.ID, body)
				if err != nil {
					return err
				}
				if a.flags.json {
					return a.printJSON(raw)
				}
				a.out("%s changed: %s", render.Safe(h.ID), hostText(h))
				return nil
			})
		},
	}
	c.Flags().StringVar(&address, "address", "", "its new https address")
	c.Flags().StringVar(&prefix, "prefix", "", "the prefix of its tokens, or none for GitLab's own")
	return c
}

func newCredentialsRemoveCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <address>",
		Short: "Stop asking an address. Asks first unless --yes",
		Long: "Removes an address, by its id or URL. What it already answered stays on the\n" +
			"findings. One that came from a proposal leaves it dismissed.",
		Example: "  vora credentials remove https://gitlab.example.com\n  vora credentials remove CredHostAcme --yes",
		Args:    oneAddress,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.flags.yes && !a.env.StdinIsTerminal {
				return usageError{errors.New("remove needs --yes when it can't ask")}
			}
			return a.onAddress(cmd, args[0], func(ctx context.Context, tr *api.Tenant, h *api.CredentialHost) error {
				question := fmt.Sprintf("Stop asking %s whether leaked credentials still work?", render.Safe(h.URL))
				if !a.flags.yes && !confirm(a.env.Stdin, a.env.Stderr, question) {
					fmt.Fprintln(a.env.Stderr, "Not removed.")
					return nil
				}
				if err := tr.RemoveCredentialHost(ctx, h.ID); err != nil {
					return err
				}
				if a.flags.json {
					return nil
				}
				a.out("Removed %s: %s", render.Safe(h.ID), render.Safe(h.URL))
				if h.Kind != "gitlab" {
					a.progress("Its proposal is dismissed now: vora credentials proposals")
				}
				return nil
			})
		},
	}
}

func oneAddress(_ *cobra.Command, args []string) error {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return usageError{errors.New("this takes one address, by its id or URL")}
	}
	return nil
}

// onAddress runs do with the address ref names: its id, else its URL.
func (a *app) onAddress(cmd *cobra.Command, ref string, do func(ctx context.Context, tr *api.Tenant, h *api.CredentialHost) error) error {
	ctx := cmd.Context()
	tr, err := a.inWorkspace(ctx)
	if err != nil {
		return err
	}
	a.forbidden = "read settings"
	hosts, _, err := tr.CredentialHosts(ctx)
	if err != nil {
		return err
	}
	var found []*api.CredentialHost
	for i, h := range hosts {
		if h.ID == ref {
			found = []*api.CredentialHost{&hosts[i]}
			break
		}
		if sameAddress(h.URL, ref) {
			found = append(found, &hosts[i])
		}
	}
	switch len(found) {
	case 0:
		return notFoundError{fmt.Errorf("no address %s in this workspace: run vora credentials", render.Safe(ref))}
	case 1:
		a.forbidden = "change where credentials are checked"
		return do(ctx, tr, found[0])
	}
	return usageError{fmt.Errorf("several addresses are %s: use an id from vora credentials", render.Safe(ref))}
}

// sameAddress compares two URLs: only the scheme and host in any case, and
// without a final slash.
func sameAddress(a, b string) bool {
	plain := func(s string) string {
		u, err := url.Parse(strings.TrimRight(s, "/"))
		if err != nil {
			return s
		}
		u.Host = strings.ToLower(u.Host)
		return u.String()
	}
	return plain(a) == plain(b)
}

func newCredentialsBranchesCmd(a *app) *cobra.Command {
	var add, remove []string
	var clear bool
	c := &cobra.Command{
		Use:   "branches",
		Short: "The branches checked besides the default one",
		Long: "Shows or changes the branches where Vora also checks leaked credentials. The\n" +
			"default branch always is, and isn't in the list. A pattern takes * and ?,\n" +
			"and neither matches a slash: * alone leaves out release/1.2.",
		Example: "  vora credentials branches\n  vora credentials branches --add 'release/*' --remove hotfix\n  vora credentials branches --clear",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			change := len(add)+len(remove) > 0
			if clear && change {
				return usageError{errors.New("--clear goes alone")}
			}
			for flag, patterns := range map[string][]string{"add": add, "remove": remove} {
				if slices.ContainsFunc(patterns, func(p string) bool { return strings.TrimSpace(p) == "" }) {
					return usageError{fmt.Errorf("--%s is empty", flag)}
				}
			}
			for _, b := range add {
				if slices.Contains(remove, b) {
					return usageError{fmt.Errorf("%s is in both --add and --remove", render.Safe(b))}
				}
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read settings"
			branches, raw := []string{}, []byte(nil)
			if !clear {
				if branches, raw, err = tr.CredentialBranches(ctx); err != nil {
					return err
				}
			}
			if change || clear {
				want, err := branchesAfter(branches, add, remove)
				if err != nil {
					return err
				}
				a.forbidden = "change where credentials are checked"
				if branches, raw, err = tr.SetCredentialBranches(ctx, want); err != nil {
					return err
				}
			}
			switch {
			case a.flags.json:
				return a.printJSON(raw)
			case len(branches) == 0:
				a.out("Only the default branch.")
			}
			for _, b := range branches {
				a.out("%s", render.Safe(b))
			}
			return nil
		},
	}
	c.Flags().StringArrayVar(&add, "add", nil, "also check the branches this name or pattern matches (repeat for several)")
	c.Flags().StringArrayVar(&remove, "remove", nil, "take this name or pattern off the list (repeat for several)")
	c.Flags().BoolVar(&clear, "clear", false, "check only the default branch")
	return c
}

// branchesAfter is current without remove and with add, each once.
func branchesAfter(current, add, remove []string) ([]string, error) {
	after := append([]string{}, current...)
	for _, r := range remove {
		i := slices.Index(after, r)
		if i < 0 {
			return nil, usageError{fmt.Errorf("%s isn't in the list", render.Safe(r))}
		}
		after = slices.Delete(after, i, i+1)
	}
	for _, b := range add {
		if !slices.Contains(after, b) {
			after = append(after, b)
		}
	}
	return after, nil
}
