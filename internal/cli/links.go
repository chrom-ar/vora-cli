package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

func newReposLinksCmd(a *app) *cobra.Command {
	var add, remove, set []string
	var clear bool
	c := &cobra.Command{
		Use:   "links <repo>",
		Short: "The repositories a repository's accepted conditions are also checked on",
		Long: "Shows or changes a repository's links: the other repositories whose default\n" +
			"branches Vora also reads to check the conditions its findings are accepted\n" +
			"on. findings accept --condition uses them unless --repo says.",
		Example: "  vora repos links acme/api\n  vora repos links acme/api --add acme/infra\n  vora repos links acme/api --set acme/infra --set acme/web",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			change := len(add)+len(remove) > 0
			if countTrue(change, len(set) > 0, clear) > 1 {
				return usageError{errors.New("--set and --clear each go alone")}
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			r, err := a.repositoryFor(ctx, tr, args[0], "read repositories")
			if err != nil {
				return err
			}
			named := map[string][]api.Repository{}
			for flag, names := range map[string][]string{"add": add, "remove": remove, "set": set} {
				if named[flag], err = a.repositoriesNamed(ctx, tr, names); err != nil {
					return err
				}
			}
			var linked []api.Repository
			var raw []byte
			if len(set) == 0 && !clear {
				if linked, raw, err = tr.Links(ctx, r.ID); err != nil {
					return err
				}
			}
			if change || len(set) > 0 || clear {
				want := repositoryIDs(named["set"])
				if change {
					if want, err = linksAfter(linked, named["add"], named["remove"]); err != nil {
						return err
					}
				}
				a.forbidden = "change repositories"
				if linked, raw, err = tr.SetLinks(ctx, r.ID, want); err != nil {
					return err
				}
			}
			switch {
			case a.flags.json:
				return a.printJSON(raw)
			case len(linked) == 0:
				a.out("No linked repositories.")
			}
			for _, l := range linked {
				a.out("%s", render.Safe(l.FullName))
			}
			return nil
		},
	}
	c.Flags().StringArrayVar(&add, "add", nil, "link this repository, by its full name or id (repeat for several)")
	c.Flags().StringArrayVar(&remove, "remove", nil, "unlink this repository (repeat for several)")
	c.Flags().StringArrayVar(&set, "set", nil, "link exactly this repository (repeat for several)")
	c.Flags().BoolVar(&clear, "clear", false, "unlink them all")
	return c
}

func (a *app) repositoriesNamed(ctx context.Context, tr *api.Tenant, names []string) ([]api.Repository, error) {
	var found []api.Repository
	for _, name := range names {
		r, err := a.repository(ctx, tr, name)
		if err != nil {
			return nil, err
		}
		found = append(found, *r)
	}
	return found, nil
}

// repositoryIDs is each repository's id, once.
func repositoryIDs(rs []api.Repository) []string {
	ids := []string{}
	for _, r := range rs {
		if !slices.Contains(ids, r.ID) {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

// linksAfter is the ids to link: current's without remove and with add.
func linksAfter(current, add, remove []api.Repository) ([]string, error) {
	ids := repositoryIDs(current)
	for _, r := range remove {
		i := slices.Index(ids, r.ID)
		if i < 0 {
			return nil, usageError{fmt.Errorf("%s isn't linked", render.Safe(cmp.Or(r.FullName, r.ID)))}
		}
		ids = slices.Delete(ids, i, i+1)
	}
	for _, id := range repositoryIDs(add) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
