package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

func newProfilesSeverityCmd(a *app) *cobra.Command {
	var add, remove []string
	var clear bool
	c := &cobra.Command{
		Use:   "severity <profile>",
		Short: "The rules that set the severity of a profile's findings",
		Long: "Shows or changes a profile's severity rules, each written\n" +
			"category[:path,path]=severity. The category is one of the findings' or any;\n" +
			"without paths it's anywhere in the profile. A rule never lowers an\n" +
			"agent_manipulation finding.",
		Example: "  vora profiles severity DevOps\n" +
			"  vora profiles severity DevOps --add 'credentials:nonprod/**=low' --add any=medium\n" +
			"  vora profiles severity DevOps --remove 'credentials:nonprod/**'",
		Args: oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			change := len(add)+len(remove) > 0
			if clear && change {
				return usageError{errors.New("--clear goes alone")}
			}
			added, removed, err := severityFlags(add, remove)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read profiles"
			p, err := a.profileID(ctx, tr, args[0])
			if err != nil {
				return err
			}
			raw := []byte(p.Raw)
			if change || clear {
				if p, raw, err = a.setSeverity(ctx, tr, p, added, removed, clear); err != nil {
					return err
				}
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			if len(p.SeverityRules) == 0 {
				a.out("No severity rules: findings keep what the reviewers say.")
			} else {
				a.out("%s", severityTable(p.SeverityRules))
			}
			if change || clear {
				a.progress("Open findings change within minutes.")
			}
			return nil
		},
	}
	c.Flags().StringArrayVar(&add, "add", nil, "add this rule, or change the one with its category and paths (repeat for several)")
	c.Flags().StringArrayVar(&remove, "remove", nil, "remove the rule with this category and paths (repeat for several)")
	c.Flags().BoolVar(&clear, "clear", false, "remove them all")
	return c
}

func (a *app) setSeverity(ctx context.Context, tr *api.Tenant, p *api.Profile, add, remove []api.SeverityRule, clear bool) (*api.Profile, []byte, error) {
	rules := []api.SeverityRule{}
	if !clear {
		var err error
		if rules, err = severityAfter(p.SeverityRules, add, remove); err != nil {
			return nil, nil, err
		}
	}
	a.forbidden = "change profiles"
	return tr.UpdateProfile(ctx, p.ID, map[string]any{"severity_rules": rules})
}

func severityFlags(add, remove []string) (added, removed []api.SeverityRule, err error) {
	for _, s := range add {
		r, err := parseSeverityRule(s)
		if err != nil {
			return nil, nil, err
		}
		added = append(added, r)
	}
	for _, s := range remove {
		r, err := parseSeverityTarget(s)
		if err != nil {
			return nil, nil, err
		}
		removed = append(removed, r)
	}
	return added, removed, nil
}

// parseSeverityRule reads credentials:nonprod/**,test/**=low. Paths may
// hold an =, so the last one counts.
func parseSeverityRule(s string) (api.SeverityRule, error) {
	i := strings.LastIndex(s, "=")
	if i < 0 {
		return api.SeverityRule{}, usageError{fmt.Errorf("%q: a rule is category[:path,path]=severity, as credentials:nonprod/**=low", s)}
	}
	r, err := parseSeverityTarget(s[:i])
	if err != nil {
		return r, err
	}
	r.Severity = strings.TrimSpace(s[i+1:])
	return r, oneOf("severity", cmp.Or(r.Severity, " "), severities...)
}

// parseSeverityTarget reads what a rule is about: credentials:nonprod/**.
func parseSeverityTarget(s string) (api.SeverityRule, error) {
	category, paths, some := strings.Cut(s, ":")
	r := api.SeverityRule{Category: strings.TrimSpace(category), Paths: []string{}}
	for p := range strings.SplitSeq(paths, ",") {
		if p = strings.TrimSpace(p); p != "" {
			r.Paths = append(r.Paths, p)
		}
	}
	if some && len(r.Paths) == 0 {
		return r, usageError{fmt.Errorf("%q names no path after the colon: leave the colon out for any path", s)}
	}
	return r, oneOf("category", cmp.Or(r.Category, " "), append(slices.Clone(findingCategories), "any")...)
}

// severityAfter is current without remove and with add, which takes the
// place of a rule about the same category and paths.
func severityAfter(current, add, remove []api.SeverityRule) ([]api.SeverityRule, error) {
	rules := slices.Clone(current)
	index := func(r api.SeverityRule) int {
		return slices.IndexFunc(rules, func(x api.SeverityRule) bool { return sameTarget(x, r) })
	}
	for _, r := range remove {
		i := index(r)
		if i < 0 {
			return nil, usageError{fmt.Errorf("no severity rule for %s", render.Safe(targetText(r)))}
		}
		rules = slices.Delete(rules, i, i+1)
	}
	for _, r := range add {
		if i := index(r); i >= 0 {
			rules[i] = r
			continue
		}
		rules = append(rules, r)
	}
	return rules, nil
}

// sameTarget compares what two rules are about as they are written on the
// command line, where a comma in a path reads as two paths.
func sameTarget(a, b api.SeverityRule) bool {
	written := func(r api.SeverityRule) []string {
		return slices.Sorted(strings.SplitSeq(strings.Join(r.Paths, ","), ","))
	}
	return a.Category == b.Category && slices.Equal(written(a), written(b))
}

func targetText(r api.SeverityRule) string {
	if len(r.Paths) == 0 {
		return r.Category
	}
	return r.Category + ":" + strings.Join(r.Paths, ",")
}

func severityTable(rules []api.SeverityRule) string {
	rows := make([][]string, 0, len(rules))
	for _, r := range rules {
		rows = append(rows, []string{r.Category, cmp.Or(strings.Join(r.Paths, ", "), "(any)"), r.Severity})
	}
	return trimTable(render.Table([]string{"CATEGORY", "PATHS", "SEVERITY"}, rows))
}
