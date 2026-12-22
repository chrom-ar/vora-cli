package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

func newProfilesCmd(a *app) *cobra.Command {
	return group("profiles", "Teams' parts of the workspace: what they own, who decides there",
		"  vora profiles list\n  vora profiles show DevOps\n  vora profiles members DevOps --add luis@acme.example",
		newProfilesListCmd(a), newProfilesShowCmd(a), newProfilesCreateCmd(a), newProfilesEditCmd(a),
		newProfilesDeleteCmd(a), newProfilesMembersCmd(a), newProfilesSeverityCmd(a), newProfilesModeCmd(a))
}

// matchProfile is the profile ref names: its id exactly, else its name
// in any case.
func matchProfile(ps []api.Profile, ref string) *api.Profile {
	for i := range ps {
		if ps[i].ID == ref {
			return &ps[i]
		}
	}
	for i := range ps {
		if strings.EqualFold(ps[i].Name, ref) {
			return &ps[i]
		}
	}
	return nil
}

// profileID is the workspace's profile ref names, by id or name.
func (a *app) profileID(ctx context.Context, tr *api.Tenant, ref string) (*api.Profile, error) {
	ps, _, err := tr.Profiles(ctx)
	if err != nil {
		return nil, err
	}
	if p := matchProfile(ps, ref); p != nil {
		return p, nil
	}
	return nil, notFoundError{fmt.Errorf("no profile %s in this workspace: run vora profiles list", render.Safe(ref))}
}

// parseScope reads acme/api-* or acme/api:deploy/**,terraform/**.
func parseScope(s string) (api.ScopeEntry, error) {
	repo, paths, _ := strings.Cut(s, ":")
	e := api.ScopeEntry{Repository: strings.TrimSpace(repo), Paths: []string{}}
	if e.Repository == "" {
		return e, usageError{fmt.Errorf("%q: a scope entry needs a repository, as acme/api or acme/api:src/**", s)}
	}
	for p := range strings.SplitSeq(paths, ",") {
		if p = strings.TrimSpace(p); p != "" {
			e.Paths = append(e.Paths, p)
		}
	}
	return e, nil
}

func parseScopes(ss []string) ([]api.ScopeEntry, error) {
	out := []api.ScopeEntry{}
	for _, s := range ss {
		e, err := parseScope(s)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// gates are the merge gates as vora names them, and as Vora does.
func gates() map[string]string {
	return map[string]string{"none": "never", "high": "high", "medium": "high_medium", "any": "any"}
}

// gateName is Vora's gate as --gate takes it.
func gateName(gate string) string {
	for name, g := range gates() {
		if g == gate {
			return name
		}
	}
	return gate
}

// gateValue is --gate as Vora takes it: repository is nil, following
// each repository's own.
func gateValue(s string) (any, error) {
	if s == "repository" {
		return nil, nil
	}
	if gate, ok := gates()[s]; ok {
		return gate, nil
	}
	return nil, usageError{fmt.Errorf("unknown gate %q: none, high, medium, any, or repository", s)}
}

func scopeText(e api.ScopeEntry) string {
	if len(e.Paths) == 0 {
		return e.Repository + " (whole)"
	}
	return e.Repository + ": " + strings.Join(e.Paths, ", ")
}

func memberName(m api.Member) string {
	var parts []string
	for _, p := range []*string{m.Name, m.LastName} {
		if p != nil && *p != "" {
			parts = append(parts, *p)
		}
	}
	return strings.Join(parts, " ")
}

func memberTable(ms []api.Member) string {
	rows := make([][]string, 0, len(ms))
	for _, m := range ms {
		lead := ""
		if m.Lead {
			lead = "lead"
		}
		rows = append(rows, []string{m.Email, memberName(m), lead})
	}
	return trimTable(render.Table([]string{"EMAIL", "NAME", "LEAD"}, rows))
}

func leadsText(ms []api.Member) string {
	var leads []string
	for _, m := range ms {
		if m.Lead {
			leads = append(leads, m.Email)
		}
	}
	if len(leads) == 0 {
		return "-"
	}
	return strings.Join(leads, ",")
}

func gateText(g *string) string {
	if g == nil {
		return "-"
	}
	return gateName(*g)
}

func newProfilesListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "The workspace's profiles, by name",
		Example: "  vora profiles list\n  vora profiles list --json",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			a.forbidden = "read profiles"
			ps, raw, err := tr.Profiles(cmd.Context())
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			if len(ps) == 0 {
				a.out("No profiles yet: vora profiles create")
				return nil
			}
			rows := make([][]string, 0, len(ps))
			for _, p := range ps {
				rows = append(rows, []string{p.ID, p.Name, leadsText(p.Members), strconv.Itoa(len(p.Members)),
					strconv.Itoa(p.Repositories), gateText(p.StatusGate)})
			}
			a.out("%s", trimTable(render.Table([]string{"PROFILE", "NAME", "LEADS", "MEMBERS", "REPOS", "GATE"}, rows)))
			return nil
		},
	}
}

func newProfilesShowCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "show <profile>",
		Short:   "One profile: what it owns, its gate, its people",
		Example: "  vora profiles show DevOps\n  vora profiles show PrfDevOps7Kq2 --json",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read profiles"
			found, err := a.profileID(ctx, tr, args[0])
			if err != nil {
				return err
			}
			p, raw, err := tr.Profile(ctx, found.ID)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.printProfile(p)
			return nil
		},
	}
}

func (a *app) printProfile(p *api.Profile) {
	a.out("Profile %s: %s", render.Safe(p.ID), render.Safe(p.Name))
	var fields [][2]string
	for i, e := range p.Scope {
		label := ""
		if i == 0 {
			label = "Scope"
		}
		fields = append(fields, [2]string{label, scopeText(e)})
	}
	if len(p.Scope) == 0 {
		fields = append(fields, [2]string{"Scope", "none"})
	}
	ctxText := "-"
	if p.Context != nil && *p.Context != "" {
		ctxText = firstLine(*p.Context, 80)
	}
	fields = append(fields, [2]string{"Repositories", strconv.Itoa(p.Repositories)},
		[2]string{"Gate", cmpGate(p.StatusGate)}, [2]string{"Context", ctxText},
		[2]string{"URL", p.WebURL}, [2]string{"Id", p.ID})
	a.fields(fields)
	if len(p.SeverityRules) > 0 {
		a.out("\n%s", severityTable(p.SeverityRules))
	}
	if len(p.Members) == 0 {
		a.out("\nNo one yet: vora profiles members %s --add <email>", render.Safe(p.ID))
		return
	}
	a.out("\n%s", memberTable(p.Members))
}

func cmpGate(g *string) string {
	if g == nil {
		return "each repository's own"
	}
	return gateName(*g)
}

// profileFields are the flags create and edit share.
type profileFields struct {
	name, context, gate string
	scope               []string
}

func (f *profileFields) add(c *cobra.Command, edit bool) {
	if edit {
		c.Flags().StringVar(&f.name, "name", "", "its name")
	}
	c.Flags().StringArrayVar(&f.scope, "scope", nil, "what it owns: acme/api-*, or acme/api:src/**,deploy/** (repeat for several; on edit, replaces them all)")
	c.Flags().StringVar(&f.context, "context", "", "what its reviewers are told; on edit, empty clears it")
	c.Flags().StringVar(&f.gate, "gate", "", "the merge gate: none, high, medium, any, or repository (each repository's own)")
}

// body is what the flags set; create always sends a scope.
func (f *profileFields) body(cmd *cobra.Command, create bool) (map[string]any, error) {
	body := map[string]any{}
	changed := cmd.Flags().Changed
	if changed("name") {
		body["name"] = f.name
	}
	if create || changed("scope") {
		s, err := parseScopes(f.scope)
		if err != nil {
			return nil, err
		}
		body["scope"] = s
	}
	if changed("context") {
		body["context"] = nilIfEmpty(f.context)
	}
	if changed("gate") {
		g, err := gateValue(f.gate)
		if err != nil {
			return nil, err
		}
		body["status_gate"] = g
	}
	return body, nil
}

func newProfilesCreateCmd(a *app) *cobra.Command {
	var f profileFields
	c := &cobra.Command{
		Use:     "create <name>",
		Short:   "Add a profile: a name and what it owns",
		Example: "  vora profiles create Quality --scope 'acme/web:test/**'\n  vora profiles create DevOps --scope 'acme/infra-*' --gate high",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := f.body(cmd, true)
			if err != nil {
				return err
			}
			body["name"] = args[0]
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			a.forbidden = "change profiles"
			p, raw, err := tr.CreateProfile(cmd.Context(), body)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.out("Profile %s created: %s", render.Safe(p.ID), render.Safe(p.Name))
			return nil
		},
	}
	f.add(c, false)
	return c
}

func newProfilesEditCmd(a *app) *cobra.Command {
	var f profileFields
	c := &cobra.Command{
		Use:     "edit <profile>",
		Short:   "Change a profile's name, scope, context or gate",
		Example: "  vora profiles edit DevOps --gate high\n  vora profiles edit DevOps --context ''",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := f.body(cmd, false)
			if err != nil {
				return err
			}
			if len(body) == 0 {
				return usageError{errors.New("edit needs at least one of --name, --scope, --context, --gate")}
			}
			return a.profileWrite(cmd, args[0], func(ctx context.Context, tr *api.Tenant, p *api.Profile) error {
				_, raw, err := tr.UpdateProfile(ctx, p.ID, body)
				if err != nil {
					return err
				}
				if a.flags.json {
					return a.printJSON(raw)
				}
				a.out("Profile %s changed.", render.Safe(p.ID))
				return nil
			})
		},
	}
	f.add(c, true)
	return c
}

func newProfilesDeleteCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "delete <profile>",
		Short:   "Delete a profile; its rules retire. Asks first unless --yes",
		Example: "  vora profiles delete Quality\n  vora profiles delete Quality --yes",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.flags.yes && !a.env.StdinIsTerminal {
				return usageError{errors.New("delete needs --yes when it can't ask")}
			}
			return a.profileWrite(cmd, args[0], func(ctx context.Context, tr *api.Tenant, p *api.Profile) error {
				question := fmt.Sprintf("Delete profile %s (%s)? Its rules retire and what they resolved reopens.", render.Safe(p.ID), render.Safe(p.Name))
				if !a.flags.yes && !confirm(a.env.Stdin, a.env.Stderr, question) {
					fmt.Fprintln(a.env.Stderr, "Not deleted.")
					return nil
				}
				if err := tr.DeleteProfile(ctx, p.ID); err != nil {
					return err
				}
				if !a.flags.json {
					a.out("Profile %s deleted.", render.Safe(p.ID))
				}
				return nil
			})
		},
	}
}

// profileWrite finds the profile ref names (hinting "read profiles"),
// then makes the call (hinting "change profiles").
func (a *app) profileWrite(cmd *cobra.Command, ref string, call func(ctx context.Context, tr *api.Tenant, p *api.Profile) error) error {
	ctx := cmd.Context()
	tr, err := a.inWorkspace(ctx)
	if err != nil {
		return err
	}
	a.forbidden = "read profiles"
	p, err := a.profileID(ctx, tr, ref)
	if err != nil {
		return err
	}
	a.forbidden = "change profiles"
	return call(ctx, tr, p)
}

var modeMeaning = map[string]string{
	"strict": "strict: a finding in several profiles is decided only by someone on all of them.",
	"any":    "any: a finding in several profiles is decided by someone on any of them.",
}

func newProfilesModeCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "mode [strict|any]",
		Short:   "Who decides a finding in several profiles: shown, or set",
		Example: "  vora profiles mode\n  vora profiles mode any",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 1 || len(args) == 1 && modeMeaning[args[0]] == "" {
				return usageError{errors.New("the mode is strict or any")}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			var mode string
			var raw []byte
			if len(args) == 0 {
				a.forbidden = "read profiles"
				mode, raw, err = tr.ProfileMode(cmd.Context())
			} else {
				a.forbidden = "change profiles"
				mode, raw, err = tr.SetProfileMode(cmd.Context(), args[0])
			}
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.out("Profile mode: %s", render.Safe(mode))
			if m := modeMeaning[mode]; m != "" {
				a.out("%s", m)
			}
			return nil
		},
	}
}

// membersAfter is the member list to PUT: current changed by add, lead
// and remove (emails in any case), or, with set, only add and lead.
// People kept go by user_id, new ones by email; lead is sent when true.
func membersAfter(current []api.Member, add, lead, remove []string, set bool) ([]map[string]any, error) {
	if set && len(remove) > 0 {
		return nil, usageError{errors.New("--set takes --add and --lead only")}
	}
	for _, r := range remove {
		for _, e := range slices.Concat(add, lead) {
			if strings.EqualFold(r, e) {
				return nil, usageError{fmt.Errorf("%s is both added and removed", render.Safe(r))}
			}
		}
	}
	type entry struct {
		userID, email string
		lead          bool
	}
	var list []*entry
	find := func(email string) *entry {
		for _, e := range list {
			if strings.EqualFold(e.email, email) {
				return e
			}
		}
		return nil
	}
	if !set {
		for _, m := range current {
			list = append(list, &entry{userID: m.UserID, email: m.Email, lead: m.Lead})
		}
	}
	for _, r := range remove {
		e := find(r)
		if e == nil {
			return nil, usageError{fmt.Errorf("%s isn't on this profile", render.Safe(r))}
		}
		list = slices.DeleteFunc(list, func(x *entry) bool { return x == e })
	}
	put := func(email string, asLead bool) {
		if e := find(email); e != nil {
			e.lead = e.lead || asLead
			return
		}
		list = append(list, &entry{email: email, lead: asLead})
	}
	for _, l := range lead {
		put(l, true)
	}
	for _, a := range add {
		put(a, false)
	}
	out := make([]map[string]any, 0, len(list))
	for _, e := range list {
		m := map[string]any{}
		if e.userID != "" {
			m["user_id"] = e.userID
		} else {
			m["email"] = e.email
		}
		if e.lead {
			m["lead"] = true
		}
		out = append(out, m)
	}
	return out, nil
}

func newProfilesMembersCmd(a *app) *cobra.Command {
	var add, lead, remove []string
	var set bool
	c := &cobra.Command{
		Use:   "members <profile>",
		Short: "A profile's people: listed, or changed by email",
		Example: "  vora profiles members DevOps\n" +
			"  vora profiles members DevOps --add luis@acme.example --lead ana@acme.example\n" +
			"  vora profiles members DevOps --remove diego@acme.example\n" +
			"  vora profiles members DevOps --set --lead ana@acme.example --add luis@acme.example",
		Args: oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			change := len(add)+len(lead)+len(remove) > 0
			if set && !change {
				return usageError{errors.New("--set needs the people: --add and --lead")}
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read profiles"
			found, err := a.profileID(ctx, tr, args[0])
			if err != nil {
				return err
			}
			p, raw, err := tr.Profile(ctx, found.ID)
			if err != nil {
				return err
			}
			if change {
				members, err := membersAfter(p.Members, add, lead, remove, set)
				if err != nil {
					return err
				}
				a.forbidden = "change profiles"
				if p, raw, err = tr.SetMembers(ctx, p.ID, members); err != nil {
					return err
				}
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			if change {
				leads := 0
				for _, m := range p.Members {
					if m.Lead {
						leads++
					}
				}
				a.out("Profile %s: %s, %s.", render.Safe(p.ID), plural(len(p.Members), "member"), plural(leads, "lead"))
			}
			if len(p.Members) == 0 {
				a.out("No one yet: vora profiles members %s --add <email>", render.Safe(p.ID))
				return nil
			}
			a.out("%s", memberTable(p.Members))
			return nil
		},
	}
	c.Flags().StringArrayVar(&add, "add", nil, "add someone by email (repeat for several)")
	c.Flags().StringArrayVar(&lead, "lead", nil, "add someone as a lead, or make them one")
	c.Flags().StringArrayVar(&remove, "remove", nil, "take someone off, by email")
	c.Flags().BoolVar(&set, "set", false, "the --add and --lead people are the whole list")
	return c
}
