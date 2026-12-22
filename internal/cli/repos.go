package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
	"github.com/chrom-ar/vora-cli/internal/target"
	"github.com/spf13/cobra"
)

var repositoryStatuses = []string{"active", "disconnected", "archived", "ignored"}

func newReposCmd(a *app) *cobra.Command {
	return group("repos", "Your repositories", "  vora repos list", newReposListCmd(a), newReposLinksCmd(a))
}

func newReposListCmd(a *app) *cobra.Command {
	var l listFlags
	var status, search string
	c := &cobra.Command{
		Use:     "list",
		Short:   "The repositories of this workspace, which a scan needs",
		Example: "  vora repos list\n  vora repos list --search api --json\n  vora repos list --status active",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := oneOf("repository status", status, repositoryStatuses...); err != nil {
				return err
			}
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			a.forbidden = "read repositories"
			return printList(cmd.Context(), a, tr, "/repositories", api.Query{"status": {status}, "search": {search}}, &l,
				func(repos []api.Repository) string {
					rows := make([][]string, 0, len(repos))
					for _, r := range repos {
						rows = append(rows, []string{r.FullName, r.Provider, r.DefaultBranch, r.Status})
					}
					return render.Table([]string{"REPOSITORY", "PROVIDER", "DEFAULT BRANCH", "STATUS"}, rows)
				}, "This workspace has no repositories.")
		},
	}
	l.add(c)
	c.Flags().StringVar(&status, "status", "", "only these: active, disconnected, archived or ignored")
	c.Flags().StringVar(&search, "search", "", "only repositories whose owner, name or full name has this")
	return c
}

// repository is the repository a command line names: a Vora id is taken
// as it is; a full name is looked up and matched exactly.
func (a *app) repository(ctx context.Context, tr *api.Tenant, nameOrID string) (*api.Repository, error) {
	if target.IsID(nameOrID) {
		return &api.Repository{ID: nameOrID}, nil
	}
	found, err := tr.RepositoriesNamed(ctx, nameOrID)
	if err != nil {
		return nil, err
	}
	switch len(found) {
	case 1:
		return &found[0], nil
	case 0:
		return nil, notFoundError{fmt.Errorf("no repository named %q in this workspace: run vora repos list", nameOrID)}
	}
	ids := make([]string, 0, len(found))
	for _, r := range found {
		ids = append(ids, r.ID)
	}
	return nil, usageError{fmt.Errorf("several repositories are named %q: use an id: %s", nameOrID, strings.Join(ids, ", "))}
}
