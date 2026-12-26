package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

// failOn is a scanError when the finished scan s can't pass --fail-on, by
// what Vora's merge gate counts: findings at or above severity that still
// need action, and conditions broken or unconfirmed. A scan that didn't
// review everything can't pass either.
func (a *app) failOn(ctx context.Context, tr *api.Tenant, s *api.Scan, severity string) error {
	levels, err := severityLevels(severity)
	if err != nil || len(levels) == 0 {
		return err
	}
	page, err := tr.Findings(ctx, gateQuery(s, levels), true)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(page.Items))
	for _, f := range page.Items {
		ids = append(ids, shortID(f.ID))
	}
	// The scan's own count also has the findings a later scan found again,
	// which the list no longer gives as this one's.
	counted := 0
	for _, level := range levels {
		counted += s.BySeverity[level]
	}
	switch {
	case len(ids) > 0:
		return scanError{code: "fail_on", message: fmt.Sprintf("%s at or above %s: %s", plural(len(ids), "finding"), severity, strings.Join(ids, ", "))}
	case counted > 0:
		return scanError{code: "fail_on", message: fmt.Sprintf("%s at or above %s still need action: vora scans show %s", plural(counted, "finding"), severity, render.Safe(s.ID))}
	case len(s.BrokenConditions) > 0:
		return cannotPass("broken_conditions", "accepted risks no longer hold, or could not be confirmed")
	case s.Incomplete():
		return cannotPass("not_reviewed", "the scan didn't review everything")
	}
	return nil
}

func cannotPass(code, why string) error {
	return scanError{code: code, message: why + ", so --fail-on can't pass"}
}

// gateQuery asks for the findings that still need action: a pull request's,
// whichever of its scans found them, or the scan's.
func gateQuery(s *api.Scan, levels []string) api.Query {
	query := api.Query{"status": {"actionable"}, "severity": levels}
	if s.PullRequest == nil {
		query["scan_id"] = []string{s.ID}
		return query
	}
	query["repository_id"] = []string{s.Repository.ID}
	query["pull_request"] = []string{strconv.Itoa(s.PullRequest.Number)}
	return query
}

// brokenConditions lists the accepted risks a merge request breaks the
// condition of, or leaves unconfirmed.
func (a *app) brokenConditions(s *api.Scan) {
	if len(s.BrokenConditions) == 0 {
		return
	}
	a.out("Accepted risks whose condition no longer holds, or could not be confirmed:")
	for _, c := range s.BrokenConditions {
		a.out("  %s  %-7s  %s: %s", shortID(c.FindingID), render.Safe(c.Verdict), render.Safe(c.Title), render.Safe(c.Condition))
		if c.Explanation != "" {
			a.out("      %s", render.Safe(c.Explanation))
		}
	}
}
