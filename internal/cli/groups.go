package cli

import (
	"cmp"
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

// groupNamed is the workspace's group ref names: its id, else its name in
// any case.
func groupNamed(ctx context.Context, tr *api.Tenant, ref string) (*api.Group, error) {
	gs, _, err := tr.Groups(ctx)
	if err != nil {
		return nil, err
	}
	var named []*api.Group
	var ids []string
	for i := range gs {
		if gs[i].ID == ref {
			return &gs[i], nil
		}
		if strings.EqualFold(gs[i].Name, ref) {
			named = append(named, &gs[i])
			ids = append(ids, gs[i].ID)
		}
	}
	switch len(named) {
	case 0:
		return nil, notFoundError{fmt.Errorf("no group %s in this workspace: run vora groups list", render.Safe(ref))}
	case 1:
		return named[0], nil
	}
	return nil, usageError{fmt.Errorf("several groups are named %s: use an id: %s", render.Safe(ref), strings.Join(ids, ", "))}
}

func newGroupsCmd(a *app) *cobra.Command {
	return group("groups", "Findings that share one cause, decided together",
		"  vora groups suggestions\n  vora groups create 'AWS keys' --suggestion c0ffeec0\n  vora findings list --group 'AWS keys'",
		newGroupsListCmd(a), newGroupsSuggestionsCmd(a), newGroupsShowCmd(a), newGroupsCreateCmd(a), newGroupsEditCmd(a),
		newGroupsDeleteCmd(a),
		newGroupsMembersCmd(a, groupChange{verb: "add", did: "added to", missed: "already there", send: (*api.Tenant).AddToGroup}),
		newGroupsMembersCmd(a, groupChange{verb: "remove", did: "removed from", missed: "not in the group", send: (*api.Tenant).RemoveFromGroup}))
}

func newGroupsListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "The groups of this workspace, by name",
		Example: "  vora groups list\n  vora groups list --json",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			a.forbidden = "read findings"
			gs, raw, err := tr.Groups(cmd.Context())
			switch {
			case err != nil:
				return err
			case a.flags.json:
				return a.printJSON(raw)
			case len(gs) == 0:
				a.out("No groups yet: vora groups suggestions")
				return nil
			}
			rows := make([][]string, 0, len(gs))
			for _, g := range gs {
				rows = append(rows, []string{g.ID, render.Clip(g.Name, 60), strconv.Itoa(g.Findings), strconv.Itoa(g.Open), strconv.Itoa(g.Repositories)})
			}
			a.out("%s", trimTable(render.Table([]string{"GROUP", "NAME", "FINDINGS", "OPEN", "REPOS"}, rows)))
			return nil
		},
	}
}

func newGroupsSuggestionsCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "suggestions",
		Short: "Open findings outside any group that look like one cause",
		Long: "Lists sets of open findings outside any group whose category and title\n" +
			"match, the largest first. GROUP is the group already made from that cause:\n" +
			"taking the suggestion adds to it.",
		Example: "  vora groups suggestions\n  vora groups create 'AWS keys' --suggestion c0ffeec0",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read findings"
			ss, raw, err := tr.Suggestions(ctx)
			switch {
			case err != nil:
				return err
			case a.flags.json:
				return a.printJSON(raw)
			case len(ss) == 0:
				a.out("No suggestions: no open findings outside a group look alike.")
				return nil
			}
			names := map[string]string{"": "-"}
			if slices.ContainsFunc(ss, func(s api.Suggestion) bool { return s.GroupID != "" }) {
				gs, _, err := tr.Groups(ctx)
				if err != nil {
					return err
				}
				for _, g := range gs {
					names[g.ID] = g.Name
				}
			}
			rows := make([][]string, 0, len(ss))
			for _, s := range ss {
				rows = append(rows, []string{shortID(s.Key), strconv.Itoa(s.Findings), strconv.Itoa(s.Repositories), s.Category,
					render.Clip(s.Title, 60), cmp.Or(names[s.GroupID], s.GroupID)})
			}
			a.out("%s", trimTable(render.Table([]string{"KEY", "FINDINGS", "REPOS", "CATEGORY", "TITLE", "GROUP"}, rows)))
			return nil
		},
	}
}

func newGroupsShowCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "show <group>",
		Short:   "One group, by its name or id",
		Example: "  vora groups show 'AWS keys'\n  vora groups show GrpKeys7Kq2Xa --json",
		Args:    oneGroup,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.onGroup(cmd, args[0], func(_ context.Context, _ *api.Tenant, g *api.Group) error {
				if a.flags.json {
					return a.printJSON(g.Raw)
				}
				repos := "repositories"
				if g.Repositories == 1 {
					repos = "repository"
				}
				a.out("Group %s: %s", render.Safe(g.ID), render.Safe(g.Name))
				fields := [][2]string{{"Findings", fmt.Sprintf("%d, %d open, in %d %s", g.Findings, g.Open, g.Repositories, repos)}, {"URL", g.WebURL}}
				if g.Note != "" {
					fields = append([][2]string{{"Note", g.Note}}, fields...)
				}
				a.fields(fields)
				a.out("\nvora findings list --group %s", render.Safe(g.ID))
				return nil
			})
		},
	}
}

func newGroupsCreateCmd(a *app) *cobra.Command {
	var note, suggestion string
	c := &cobra.Command{
		Use:   "create <name> [<finding>…]",
		Short: "Make a group, empty, from findings, or from a suggestion",
		Long: "Makes a group. Findings are ids, their first eight or more characters, or\n" +
			"web addresses; one already in another group moves. A --suggestion brings\n" +
			"its own findings, and adds to the group already made from that cause.",
		Example: "  vora groups create 'Role checks' 3f1c9a52 c238366c --note 'One middleware is missing'\n" +
			"  vora groups create 'AWS keys' --suggestion c0ffeec0",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
				return usageError{errors.New("create takes the group's name")}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if suggestion != "" && len(args) > 1 {
				return usageError{errors.New("a suggestion brings its own findings: leave them out")}
			}
			if suggestion != "" && len(suggestion) < 8 {
				return usageError{errors.New("--suggestion takes a key's first eight or more characters: run vora groups suggestions")}
			}
			refs, err := a.findingRefs(args[1:])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read findings"
			body := map[string]any{"name": args[0]}
			if note != "" {
				body["note"] = note
			}
			ids, err := fullFindingIDs(ctx, tr, refs)
			if err != nil {
				return err
			}
			if len(ids) > 0 {
				body["finding_ids"] = ids
			}
			madeBefore := ""
			if suggestion != "" {
				s, err := suggestionNamed(ctx, tr, suggestion)
				if err != nil {
					return err
				}
				body["suggestion"], madeBefore = s.Key, s.GroupID
			}
			a.forbidden = "change groups"
			g, raw, err := tr.CreateGroup(ctx, body)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			did := "Group %s created: %s (%s)"
			if suggestion != "" && (g.ID == madeBefore || g.Name != strings.TrimSpace(args[0])) {
				did = "Added to group %s, already made from that cause: %s (%s)"
			}
			a.out(did, render.Safe(g.ID), render.Safe(g.Name), plural(g.Findings, "finding"))
			if g.Findings < len(ids) {
				a.progress("The rest aren't in this workspace.")
			}
			return nil
		},
	}
	c.Flags().StringVar(&note, "note", "", "what they share, up to 2,000 characters")
	c.Flags().StringVar(&suggestion, "suggestion", "", "take this suggestion's findings, by its key's first eight or more characters")
	return c
}

// suggestionNamed is the suggestion whose key prefix starts.
func suggestionNamed(ctx context.Context, tr *api.Tenant, prefix string) (*api.Suggestion, error) {
	ss, _, err := tr.Suggestions(ctx)
	if err != nil {
		return nil, err
	}
	var found *api.Suggestion
	var keys []string
	for i, s := range ss {
		if strings.HasPrefix(s.Key, prefix) {
			found = &ss[i]
			keys = append(keys, s.Key)
		}
	}
	switch len(keys) {
	case 0:
		return nil, notFoundError{fmt.Errorf("no suggestion %s: run vora groups suggestions", render.Safe(prefix))}
	case 1:
		return found, nil
	}
	return nil, usageError{fmt.Errorf("%s starts several suggestions: give more of its key: %s", prefix, strings.Join(keys, ", "))}
}

func newGroupsEditCmd(a *app) *cobra.Command {
	var name, note string
	c := &cobra.Command{
		Use:     "edit <group>",
		Short:   "Rename a group or change its note",
		Example: "  vora groups edit 'AWS keys' --name 'Leaked AWS keys'\n  vora groups edit 'AWS keys' --note ''",
		Args:    oneGroup,
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if cmd.Flags().Changed("name") {
				body["name"] = name
			}
			if cmd.Flags().Changed("note") {
				body["note"] = nilIfEmpty(note)
			}
			if len(body) == 0 {
				return usageError{errors.New("edit needs at least one of --name, --note")}
			}
			return a.onGroup(cmd, args[0], func(ctx context.Context, tr *api.Tenant, g *api.Group) error {
				a.forbidden = "change groups"
				g, raw, err := tr.UpdateGroup(ctx, g.ID, body)
				if err != nil {
					return err
				}
				if a.flags.json {
					return a.printJSON(raw)
				}
				a.out("Group %s changed.", render.Safe(g.ID))
				return nil
			})
		},
	}
	c.Flags().StringVar(&name, "name", "", "its name")
	c.Flags().StringVar(&note, "note", "", "what its findings share; empty clears it")
	return c
}

func newGroupsDeleteCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "delete <group>",
		Short:   "Delete a group; its findings stay. Asks first unless --yes",
		Example: "  vora groups delete 'AWS keys'\n  vora groups delete 'AWS keys' --yes",
		Args:    oneGroup,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.flags.yes && !a.env.StdinIsTerminal {
				return usageError{errors.New("delete needs --yes when it can't ask")}
			}
			return a.onGroup(cmd, args[0], func(ctx context.Context, tr *api.Tenant, g *api.Group) error {
				question := fmt.Sprintf("Delete group %s (%s)? Its findings stay as they are, in no group.", render.Safe(g.ID), render.Safe(g.Name))
				if !a.flags.yes && !confirm(a.env.Stdin, a.env.Stderr, question) {
					fmt.Fprintln(a.env.Stderr, "Not deleted.")
					return nil
				}
				a.forbidden = "change groups"
				if err := tr.DeleteGroup(ctx, g.ID); err != nil {
					return err
				}
				if !a.flags.json {
					a.out("Group %s deleted. Its findings stay.", render.Safe(g.ID))
				}
				return nil
			})
		},
	}
}

// maxGroupChange is the most findings Vora takes at once.
const maxGroupChange = 1000

// groupChange is adding findings to a group, or removing them.
type groupChange struct {
	verb, did, missed string
	send              func(*api.Tenant, context.Context, string, []string) (int, []byte, error)
}

func newGroupsMembersCmd(a *app, g groupChange) *cobra.Command {
	return &cobra.Command{
		Use:     g.verb + " <group> <finding>…",
		Short:   map[string]string{"add": "Add findings to a group; one in another group moves", "remove": "Take findings out of a group"}[g.verb],
		Example: "  vora groups " + g.verb + " 'AWS keys' 3f1c9a52 c238366c",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) < 2 {
				return usageError{fmt.Errorf("%s takes a group and its findings", g.verb)}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			refs, err := a.findingRefs(args[1:])
			if err != nil {
				return err
			}
			return a.onGroup(cmd, args[0], func(ctx context.Context, tr *api.Tenant, to *api.Group) error {
				ids, err := fullFindingIDs(ctx, tr, refs)
				if err != nil {
					return err
				}
				a.forbidden = "change groups"
				n, raw, err := g.send(tr, ctx, to.ID, ids)
				if err != nil {
					return err
				}
				if a.flags.json {
					err = a.printJSON(raw)
				} else {
					a.out("%d of %s %s %s.", n, plural(len(ids), "finding"), g.did, render.Safe(to.Name))
				}
				if n < len(ids) {
					a.progress("The rest were %s, or not in this workspace.", g.missed)
				}
				return err
			})
		},
	}
}

// findingRefs is each finding refs name, once.
func (a *app) findingRefs(refs []string) ([]string, error) {
	var ids []string
	for _, ref := range refs {
		id, err := a.findingRef(ref)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) > maxGroupChange {
		return nil, usageError{fmt.Errorf("%d findings: at most %d at once", len(ids), maxGroupChange)}
	}
	return ids, nil
}

// fullFindingIDs is the whole id of each of ids, once.
func fullFindingIDs(ctx context.Context, tr *api.Tenant, ids []string) ([]string, error) {
	var full []string
	for _, id := range ids {
		id, err := fullFindingID(ctx, tr, id)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(full, id) {
			full = append(full, id)
		}
	}
	return full, nil
}

func oneGroup(_ *cobra.Command, args []string) error {
	if len(args) != 1 {
		return usageError{errors.New("this takes one group, by its name or id")}
	}
	return nil
}

// onGroup runs do with the group ref names.
func (a *app) onGroup(cmd *cobra.Command, ref string, do func(ctx context.Context, tr *api.Tenant, g *api.Group) error) error {
	ctx := cmd.Context()
	tr, err := a.inWorkspace(ctx)
	if err != nil {
		return err
	}
	a.forbidden = "read findings"
	g, err := groupNamed(ctx, tr, ref)
	if err != nil {
		return err
	}
	return do(ctx, tr, g)
}
