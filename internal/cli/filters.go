package cli

import (
	"cmp"
	"errors"
	"maps"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
)

// findingFilters are the flags that choose findings, for list and export.
type findingFilters struct {
	status, severity, category, repo, scan, scope, q string
	updatedSince, since, until, fingerprint, profile string
	group, rotation, review                          string
	pullRequest                                      int
}

func (f *findingFilters) add(c *cobra.Command) {
	c.Flags().StringVar(&f.status, "status", "open", "open (the default), acknowledged, conditional, needs_verification, dismissed, fixed, likely_fixed, actionable (open, acknowledged, needs_verification), unresolved (those and conditional) or all")
	c.Flags().StringVar(&f.severity, "severity", "", "high, medium, low or info: that level and those above; a comma list is exactly those")
	c.Flags().StringVar(&f.category, "category", "", "only this category: credentials, weak_crypto, injection, auth, logic, agent_manipulation or other")
	c.Flags().StringVar(&f.repo, "repo", "", "only one repository's, by its full name or id")
	c.Flags().StringVar(&f.scan, "scan", "", "only one scan's, by its id or web address")
	c.Flags().StringVar(&f.scope, "scope", "", "the findings kept apart for branch:<name> or commit:<sha>, not the repository's")
	c.Flags().StringVar(&f.q, "q", "", "only findings whose text matches")
	c.Flags().StringVar(&f.updatedSince, "updated-since", "", "only those changed since then, in any status unless --status says, oldest change first: a date, an RFC 3339 time or a duration back (24h, 7d)")
	c.Flags().StringVar(&f.since, "since", "", "only those found since then: a date, an RFC 3339 time or a duration back (24h, 7d)")
	c.Flags().StringVar(&f.until, "until", "", "only those found before then: a date, an RFC 3339 time or a duration back (24h, 7d)")
	c.Flags().IntVar(&f.pullRequest, "pull-request", 0, "only one pull request's, by its number; needs --repo")
	c.Flags().StringVar(&f.profile, "profile", "", "only one profile's, by its name or id (it needs leave to read profiles)")
	c.Flags().StringVar(&f.fingerprint, "fingerprint", "", "only those with this fingerprint: the same problem across branches")
	c.Flags().StringVar(&f.group, "group", "", "only one group's, by its name or id, in any status unless --status says")
	c.Flags().StringVar(&f.rotation, "rotation", "", "fixed credentials findings whose secret is still to rotate (pending) or was rotated (done)")
	c.Flags().StringVar(&f.review, "review", "", "due: accepted risks whose review date is within a week, or past")
}

// query checks the flags, then reads what they name, and is the workspace
// and the query to ask it with.
func (f *findingFilters) query(cmd *cobra.Command, a *app) (*api.Tenant, api.Query, error) {
	query, err := f.plain(cmd, a)
	if err != nil {
		return nil, nil, err
	}
	ctx := cmd.Context()
	tr, err := a.inWorkspace(ctx)
	if err != nil {
		return nil, nil, err
	}
	a.forbidden = "read findings"
	if f.repo != "" {
		r, err := a.repository(ctx, tr, f.repo)
		if err != nil {
			return nil, nil, err
		}
		query["repository_id"] = []string{r.ID}
	}
	if f.profile != "" {
		a.forbidden = "read profiles"
		p, err := a.profileID(ctx, tr, f.profile)
		if err != nil {
			return nil, nil, err
		}
		a.forbidden = "read findings"
		query["profile_id"] = []string{p.ID}
	}
	if f.group != "" {
		g, err := groupNamed(ctx, tr, f.group)
		if err != nil {
			return nil, nil, err
		}
		query["group_id"] = []string{g.ID}
	}
	if f.scan != "" {
		id, err := a.scanRef(f.scan)
		if err != nil {
			return nil, nil, err
		}
		if id, err = fullScanID(ctx, tr, id); err != nil {
			return nil, nil, err
		}
		query["scan_id"] = []string{id}
	}
	return tr, query, nil
}

// plain is the part of the query that needs no reading. Findings in a
// group, rotated or accepted are rarely open, so without --status those
// filters ask for every status.
func (f *findingFilters) plain(cmd *cobra.Command, a *app) (api.Query, error) {
	if f.updatedSince+f.group+f.rotation+f.review != "" && !cmd.Flags().Changed("status") {
		f.status = "all"
	}
	query, err := findingsStatus(f.status)
	if err != nil {
		return nil, err
	}
	levels, err := severityLevels(f.severity)
	if err != nil {
		return nil, err
	}
	if err := cmp.Or(
		oneOf("category", f.category, findingCategories...),
		oneOf("rotation", f.rotation, "pending", "done"),
		oneOf("review", f.review, "due"),
	); err != nil {
		return nil, err
	}
	if cmd.Flags().Changed("pull-request") && f.pullRequest < 1 {
		return nil, usageError{errors.New("--pull-request takes a number from 1")}
	}
	if f.pullRequest != 0 {
		if f.repo == "" {
			return nil, usageError{errors.New("--pull-request needs --repo")}
		}
		query["pull_request"] = []string{strconv.Itoa(f.pullRequest)}
	}
	for key, flag := range map[string][2]string{"updated_since": {"updated-since", f.updatedSince}, "since": {"since", f.since}, "until": {"until", f.until}} {
		v, err := whenFlag(flag[0], flag[1], a.env.Now())
		if err != nil {
			return nil, err
		}
		query[key] = []string{v}
	}
	maps.Copy(query, api.Query{
		"severity": levels, "category": {f.category}, "scope": {f.scope}, "q": {f.q},
		"fingerprint": {f.fingerprint}, "rotation": {f.rotation}, "review": {f.review},
	})
	return query, nil
}
