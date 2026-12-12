package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
	"github.com/spf13/cobra"
)

// severities is strictest first.
var severities = []string{"high", "medium", "low", "info"}

var findingStatuses = []string{"open", "acknowledged", "conditional", "needs_verification", "dismissed", "fixed", "likely_fixed", "actionable", "unresolved"}

var findingCategories = []string{"credentials", "weak_crypto", "injection", "auth", "logic", "agent_manipulation", "other"}

// severityLevels is what --severity asks Vora for: one level is it and
// those above; a comma list is exactly those.
func severityLevels(s string) ([]string, error) {
	if s == "" {
		return nil, nil
	}
	if strings.Contains(s, ",") {
		var levels []string
		for _, level := range strings.Split(s, ",") {
			if !slices.Contains(severities, level) {
				return nil, unknown("severity", level, severities)
			}
			levels = append(levels, level)
		}
		return levels, nil
	}
	i := slices.Index(severities, s)
	if i < 0 {
		return nil, unknown("severity", s, severities)
	}
	levels := slices.Clone(severities[:i+1])
	slices.Reverse(levels)
	return levels, nil
}

// findingsStatus is the query --status asks for: open by default, a
// status, actionable, or all (nothing).
func findingsStatus(s string) (api.Query, error) {
	switch s {
	case "":
		return api.Query{"status": {"open"}}, nil
	case "all":
		return api.Query{}, nil
	}
	if err := oneOf("status", s, append(slices.Clone(findingStatuses), "all")...); err != nil {
		return nil, err
	}
	return api.Query{"status": {s}}, nil
}

func newFindingsCmd(a *app) *cobra.Command {
	return group("findings", "What Vora found", "  vora findings list\n  vora findings show <id>\n  vora findings dismiss <id> --reason … --reason-code …",
		newFindingsListCmd(a), newFindingsShowCmd(a), newFindingsDismissCmd(a), newFindingsAcceptCmd(a), newFindingsReopenCmd(a), newFindingsResolveCmd(a), newFindingsRepliesCmd(a), newFindingsApplyCmd(a), newFindingsIgnoreCmd(a), newFindingsFixedCmd(a), newFindingsProofCmd(a), newFindingsProveCmd(a))
}

func newFindingsListCmd(a *app) *cobra.Command {
	var l listFlags
	var status, severity, category, repo, scan, scope, q, updatedSince, since, until, fingerprint, profile string
	var pullRequest int
	c := &cobra.Command{
		Use:   "list",
		Short: "The open findings of this workspace, newest first",
		Long: "The open findings of this workspace, newest first, or those --status says.\n" +
			"With --updated-since, every status is listed, oldest change first, unless\n" +
			"--status says: the way to keep a copy in step.",
		Example: "  vora findings list\n  vora findings list --severity high --json\n  vora findings list --status all --repo acme/api",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if updatedSince != "" && !cmd.Flags().Changed("status") {
				status = "all"
			}
			sq, err := findingsStatus(status)
			if err != nil {
				return err
			}
			levels, err := severityLevels(severity)
			if err != nil {
				return err
			}
			if err := oneOf("category", category, findingCategories...); err != nil {
				return err
			}
			if cmd.Flags().Changed("pull-request") && pullRequest < 1 {
				return usageError{errors.New("--pull-request takes a number from 1")}
			}
			if pullRequest != 0 && repo == "" {
				return usageError{errors.New("--pull-request needs --repo")}
			}
			times := api.Query{}
			for key, f := range map[string][2]string{"updated_since": {"updated-since", updatedSince}, "since": {"since", since}, "until": {"until", until}} {
				v, err := whenFlag(f[0], f[1], a.env.Now())
				if err != nil {
					return err
				}
				times[key] = []string{v}
			}
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read findings"
			query := api.Query{"status": sq["status"], "severity": levels, "category": {category}, "scope": {scope}, "q": {q}, "fingerprint": {fingerprint}}
			maps.Copy(query, times)
			if pullRequest != 0 {
				query["pull_request"] = []string{strconv.Itoa(pullRequest)}
			}
			if repo != "" {
				r, err := a.repository(ctx, tr, repo)
				if err != nil {
					return err
				}
				query["repository_id"] = []string{r.ID}
			}
			if profile != "" {
				a.forbidden = "read profiles"
				p, err := a.profileID(ctx, tr, profile)
				if err != nil {
					return err
				}
				a.forbidden = "read findings"
				query["profile_id"] = []string{p.ID}
			}
			if scan != "" {
				id, err := a.scanRef(scan)
				if err != nil {
					return err
				}
				if id, err = fullScanID(ctx, tr, id); err != nil {
					return err
				}
				query["scan_id"] = []string{id}
			}
			return printList(ctx, a, tr, "/findings", query, &l, findingTable, noFindings(status))
		},
	}
	l.add(c)
	c.Flags().StringVar(&status, "status", "open", "open (the default), acknowledged, conditional, needs_verification, dismissed, fixed, likely_fixed, actionable (open, acknowledged, needs_verification), unresolved (those and conditional) or all")
	c.Flags().StringVar(&severity, "severity", "", "high, medium, low or info: that level and those above; a comma list is exactly those")
	c.Flags().StringVar(&category, "category", "", "only this category: credentials, weak_crypto, injection, auth, logic, agent_manipulation or other")
	c.Flags().StringVar(&repo, "repo", "", "only one repository's, by its full name or id")
	c.Flags().StringVar(&scan, "scan", "", "only one scan's, by its id or web address")
	c.Flags().StringVar(&scope, "scope", "", "the findings kept apart for branch:<name> or commit:<sha>, not the repository's")
	c.Flags().StringVar(&q, "q", "", "only findings whose text matches")
	c.Flags().StringVar(&updatedSince, "updated-since", "", "only those changed since then, in any status unless --status says, oldest change first: a date, an RFC 3339 time or a duration back (24h, 7d)")
	c.Flags().StringVar(&since, "since", "", "only those found since then: a date, an RFC 3339 time or a duration back (24h, 7d)")
	c.Flags().StringVar(&until, "until", "", "only those found before then: a date, an RFC 3339 time or a duration back (24h, 7d)")
	c.Flags().IntVar(&pullRequest, "pull-request", 0, "only one pull request's, by its number; needs --repo")
	c.Flags().StringVar(&profile, "profile", "", "only one profile's, by its name or id (it needs leave to read profiles)")
	c.Flags().StringVar(&fingerprint, "fingerprint", "", "only those with this fingerprint: the same problem across branches")
	return c
}

func noFindings(status string) string {
	switch status {
	case "":
		status = "open"
	case "all":
		return "No findings."
	}
	return "No " + strings.ReplaceAll(status, "_", " ") + " findings."
}

// findingTable is a page of findings: eight characters of each id, its
// severity, status, repository, place in the code and title.
func findingTable(fs []api.Finding) string {
	rows := make([][]string, 0, len(fs))
	waiting := false
	for _, f := range fs {
		status := f.Status
		if f.Proposal != nil {
			status += "*"
			waiting = true
		}
		rows = append(rows, []string{shortID(f.ID), f.Severity, status, f.Repository.FullName, where(f), render.Clip(f.Title, 80)})
	}
	table := render.Table([]string{"ID", "SEVERITY", "STATUS", "REPOSITORY", "LOCATION", "TITLE"}, rows)
	if waiting {
		table += "\n* a reply waits for you: vora findings show <id>"
	}
	return table
}

// where is a finding's place in a table: its path and first line, if
// it has one.
func where(f api.Finding) string {
	if f.LineStart == 0 {
		return f.FilePath
	}
	return fmt.Sprintf("%s:%d", f.FilePath, f.LineStart)
}

func newFindingsShowCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "show <id|url>",
		Short: "One finding in full: where, why, and how to fix it",
		Long: "Prints a finding: its severity, status, category, place in the code, then its\n" +
			"explanation, suggestion, evidence, regression tests and preventive controls.\n" +
			"The finding is its id, its first eight or more characters, or its web\n" +
			"address on the Vora in use.",
		Example: "  vora findings show 3f1c9a52-6b7e-4d21-9c0a-52e4b6a8d0f1\n" +
			"  vora findings show https://app.vora.chrom.ar/findings/3f1c9a52-… --json",
		Args: oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := a.findingRef(args[0])
			if err != nil {
				return err
			}
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			a.forbidden = "read findings"
			f, raw, err := tr.Finding(cmd.Context(), id)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.out("%s  %s", shortID(f.ID), render.Safe(f.Title))
			status := statusText(f)
			repository := f.Repository.FullName
			if f.Ref != "" {
				repository += " on " + api.Branch(f.Ref)
			}
			var changedBy, pr string
			names := make([]string, 0, len(f.Profiles))
			for _, p := range f.Profiles {
				names = append(names, p.Name)
			}
			if f.StatusActor != nil {
				changedBy = f.StatusActor.Name
			}
			if f.PullRequest != nil {
				pr = strings.TrimSpace(fmt.Sprintf("#%d %s", f.PullRequest.Number, f.PullRequest.Title))
			}
			for _, line := range [][2]string{
				{"Severity", f.Severity}, {"Status", status}, {"Changed by", changedBy}, {"Category", f.Category}, {"CWE", f.CWE},
				{"Repository", repository}, {"Profiles", strings.Join(names, ", ")}, {"Pull request", pr}, {"Location", f.Location()}, {"Fingerprint", f.Fingerprint},
				{"Found", render.Time(f.InsertedAt, a.loc(), "2 Jan 2006 15:04")},
				{"Updated", render.Time(f.UpdatedAt, a.loc(), "2 Jan 2006 15:04")}, {"URL", f.WebURL},
			} {
				if line[1] != "" {
					a.out("%-12s %s", line[0], render.Safe(line[1]))
				}
			}
			a.conditionLines(f)
			a.proposalLines(f)
			explanation, suggestion, tests, controls, evidence := f.Prose()
			a.textSection("EXPLANATION", explanation)
			a.textSection("SUGGESTION", suggestion)
			a.evidenceSection(evidence)
			a.listSection("REGRESSION TESTS", tests)
			a.listSection("PREVENTIVE CONTROLS", controls)
			return nil
		},
	}
}

func (a *app) textSection(title, text string) {
	if text = strings.Trim(text, "\n"); text != "" {
		a.out("\n%s\n%s", title, render.SafeText(text))
	}
}

func (a *app) listSection(title string, items []string) {
	if len(items) == 0 {
		return
	}
	a.out("\n%s", title)
	for _, item := range items {
		a.out("- %s", render.SafeText(item))
	}
}

// evidenceSection prints a finding's evidence, indented, unless it is empty.
func (a *app) evidenceSection(raw json.RawMessage) {
	var evidence any
	if json.Unmarshal(raw, &evidence) != nil || evidence == nil {
		return
	}
	if empty, ok := evidence.(map[string]any); ok && len(empty) == 0 {
		return
	}
	var b bytes.Buffer
	if render.Value(&b, evidence) != nil {
		return
	}
	a.textSection("EVIDENCE", b.String())
}

// reasonCodes are why a finding can be dismissed, in the contract's order.
var reasonCodes = []string{"false_positive", "not_exploitable", "accepted_risk", "fixed_elsewhere", "duplicate", "rule"}

func newFindingsDismissCmd(a *app) *cobra.Command {
	var reason, code string
	var rule bool
	c := &cobra.Command{
		Use:   "dismiss <id|url>",
		Short: "Dismiss a finding, with a reason and one of the six reason codes",
		Example: "  vora findings dismiss 3f1c9a52 --reason 'Sanitized first' --reason-code not_exploitable\n" +
			"  vora findings dismiss 3f1c9a52 --reason 'A test fixture' --reason-code false_positive --json",
		Args: oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			if reason == "" || code == "" {
				return usageError{errors.New("dismiss needs --reason and --reason-code")}
			}
			if err := oneOf("reason code", code, reasonCodes...); err != nil {
				return err
			}
			var written *api.Rule
			err := a.change(cmd, args[0], func(ctx context.Context, tr *api.Tenant, id string) (*api.Finding, []byte, error) {
				if rule {
					a.forbidden = "change findings and write rules"
				}
				d, raw, err := tr.DismissFinding(ctx, id, reason, code, rule)
				if err != nil {
					return nil, nil, err
				}
				written = d.Rule
				return &d.Finding, raw, nil
			}, func(f *api.Finding) string { return fmt.Sprintf("dismissed (%s).", render.Safe(f.StatusReasonCode)) })
			switch {
			case err != nil || !rule:
				return err
			case written == nil:
				return errors.New("the finding is dismissed, but Vora wrote no rule: this Vora may not write rules on dismiss yet. Run vora rules create")
			case !a.flags.json:
				a.out("Rule %s written: %s", shortID(written.ID), render.Safe(written.Text()))
			}
			return nil
		},
	}
	c.Flags().StringVar(&reason, "reason", "", "why, in a few words")
	c.Flags().StringVar(&code, "reason-code", "", "one of: "+strings.Join(reasonCodes, ", "))
	c.Flags().BoolVar(&rule, "rule", false, "also write the rule that keeps it so (needs leave to write rules)")
	return c
}

func newFindingsResolveCmd(a *app) *cobra.Command {
	var reason string
	c := &cobra.Command{
		Use:     "resolve <id|url>",
		Short:   "Confirm a finding fixed",
		Example: "  vora findings resolve 3f1c9a52\n  vora findings resolve 3f1c9a52 --reason 'Patched in !42'",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.change(cmd, args[0], func(ctx context.Context, tr *api.Tenant, id string) (*api.Finding, []byte, error) {
				return tr.ResolveFinding(ctx, id, reason)
			}, func(f *api.Finding) string { return render.Safe(f.Status) + "." })
		},
	}
	c.Flags().StringVar(&reason, "reason", "", "why, in a few words (Vora's default: Confirmed fixed)")
	return c
}

func newFindingsAcceptCmd(a *app) *cobra.Command {
	var reason, condition string
	var repos []string
	c := &cobra.Command{
		Use:   "accept <id|url>",
		Short: "Accept a finding's risk, with a reason; or only while a condition holds",
		Long: "Accepts a finding's risk. With --condition, only while the condition holds:\n" +
			"Vora checks it on every scan of the default branch (and of the --repo\n" +
			"repositories) and moves the finding to needs_verification when it breaks.",
		Example: "  vora findings accept 3f1c9a52 --reason 'Known and scheduled'\n" +
			"  vora findings accept 3f1c9a52 --reason 'Reviewed with the platform team' \\\n" +
			"    --condition 'Only while the worker image is built without fixtures/' --repo acme/infra",
		Args: oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			if reason == "" {
				return usageError{errors.New("accept needs --reason")}
			}
			if len(repos) > 0 && condition == "" {
				return usageError{errors.New("--repo goes with --condition: the repositories the condition is checked on")}
			}
			return a.change(cmd, args[0], func(ctx context.Context, tr *api.Tenant, id string) (*api.Finding, []byte, error) {
				var ids []string
				for _, name := range repos {
					r, err := a.repositoryFor(ctx, tr, name, "change findings")
					if err != nil {
						return nil, nil, err
					}
					ids = append(ids, r.ID)
				}
				return tr.AcceptFinding(ctx, id, reason, condition, ids)
			}, func(f *api.Finding) string {
				if f.Condition != nil {
					return "accepted while: " + render.Safe(*f.Condition)
				}
				return "acknowledged."
			})
		},
	}
	c.Flags().StringVar(&reason, "reason", "", "why, in a few words")
	c.Flags().StringVar(&condition, "condition", "", "accept only while this holds (default-branch findings; sending it again edits it)")
	c.Flags().StringArrayVar(&repos, "repo", nil, "with --condition: also check it on this repository's default branch (repeat for several)")
	return c
}

func newFindingsReopenCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "reopen <id|url>",
		Short:   "Reopen a dismissed or accepted finding",
		Example: "  vora findings reopen 3f1c9a52",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.change(cmd, args[0], func(ctx context.Context, tr *api.Tenant, id string) (*api.Finding, []byte, error) {
				return tr.ReopenFinding(ctx, id)
			}, func(*api.Finding) string { return "open again." })
		},
	}
}

// change is what the three changes share: read the reference, ask Vora,
// print what the finding became (or its answer as is under --json).
func (a *app) change(cmd *cobra.Command, ref string,
	call func(ctx context.Context, tr *api.Tenant, id string) (*api.Finding, []byte, error),
	became func(*api.Finding) string,
) error {
	id, err := a.findingRef(ref)
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	tr, err := a.inWorkspace(ctx)
	if err != nil {
		return err
	}
	if id, err = fullFindingID(ctx, tr, id); err != nil {
		return err
	}
	a.forbidden = "change findings"
	f, raw, err := call(ctx, tr, id)
	if err != nil {
		return err
	}
	if a.flags.json {
		return a.printJSON(raw)
	}
	a.out("%s is %s", shortID(f.ID), became(f))
	return nil
}

// statusText is a finding's status, with its reason code and reason
// when it has them.
func statusText(f *api.Finding) string {
	s := f.Status
	if f.StatusReasonCode != "" {
		s += " (" + f.StatusReasonCode + ")"
	}
	if f.StatusReason != "" {
		s += ": " + f.StatusReason
	}
	return s
}

// conditionLines are what a finding was accepted on, where it's checked,
// and Vora's last check of it.
func (a *app) conditionLines(f *api.Finding) {
	if f.Condition == nil {
		return
	}
	where := []string{f.Repository.FullName}
	for _, r := range f.ConditionRepositories {
		where = append(where, r.FullName)
	}
	check := "not yet"
	if c := f.ConditionCheck; c != nil {
		check = c.Verdict + ", " + render.Ago(c.CheckedAt, a.env.Now())
		if why := cmp.Or(c.Error, c.Explanation); why != "" {
			check += ": " + firstLine(why, 100)
		}
	}
	a.fields([][2]string{{"Condition", *f.Condition}, {"Checked on", strings.Join(where, ", ")}, {"Last check", check}})
}

// proposalLines are the reply's decision waiting for a person, and what
// to run about it.
func (a *app) proposalLines(f *api.Finding) {
	p := f.Proposal
	if p == nil {
		return
	}
	text := p.Decision
	if p.ReasonCode != "" {
		text += " (" + p.ReasonCode + ")"
	}
	text += " by @" + p.AuthorLogin + ", " + render.Ago(p.PostedAt, a.env.Now())
	if why := p.Reason; p.Decision == "conditional" {
		why = p.Condition
		if why != nil {
			text += ": " + firstLine(*why, 100)
		}
	} else if why != nil {
		text += ": " + firstLine(*why, 100)
	}
	a.fields([][2]string{{"Proposal", text}})
	id := shortID(f.ID)
	a.out("%-12s vora findings apply %s or vora findings ignore %s", "", id, id)
}

func newFindingsRepliesCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "replies <id|url>",
		Short:   "The replies in a finding's merge request thread, and what Vora read in each",
		Example: "  vora findings replies 3f1c9a52\n  vora findings replies 3f1c9a52 --json",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			id, err := a.findingRef(args[0])
			if err != nil {
				return err
			}
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			if id, err = fullFindingID(ctx, tr, id); err != nil {
				return err
			}
			a.forbidden = "read findings"
			rs, raw, err := tr.Replies(ctx, id)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			if len(rs) == 0 {
				a.out("No replies.")
				return nil
			}
			rows := make([][]string, 0, len(rs))
			for _, r := range rs {
				text := "-"
				if r.Text != nil {
					text = firstLine(*r.Text, 70)
				}
				rows = append(rows, []string{shortID(r.ID), render.Ago(r.PostedAt, a.env.Now()), "@" + r.AuthorLogin,
					cmp.Or(r.Decision, "-"), r.State, text})
			}
			a.out("%s", trimTable(render.Table([]string{"REPLY", "WHEN", "BY", "DECISION", "STATE", "TEXT"}, rows)))
			return nil
		},
	}
}

func newFindingsApplyCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "apply <id|url>",
		Short:   "Make the change a reply in the merge request proposed, as you",
		Example: "  vora findings show 3f1c9a52   # the proposal\n  vora findings apply 3f1c9a52",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			var author string
			return a.change(cmd, args[0], func(ctx context.Context, tr *api.Tenant, id string) (*api.Finding, []byte, error) {
				author = a.proposalAuthor(ctx, tr, id)
				return tr.ApplyProposal(ctx, id)
			}, func(f *api.Finding) string {
				s := render.Safe(f.Status)
				if f.StatusReasonCode != "" {
					s += " (" + render.Safe(f.StatusReasonCode) + ")"
				}
				if author != "" {
					s += ", as @" + render.Safe(author) + " replied"
				}
				return s + "."
			})
		},
	}
}

func newFindingsIgnoreCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "ignore <id|url>",
		Short:   "Set aside what a reply in the merge request proposed; nothing changes",
		Example: "  vora findings ignore 3f1c9a52",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := a.findingRef(args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			if id, err = fullFindingID(ctx, tr, id); err != nil {
				return err
			}
			author := a.proposalAuthor(ctx, tr, id)
			a.forbidden = "change findings"
			_, raw, err := tr.IgnoreProposal(ctx, id)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			who := "the"
			if author != "" {
				who = "@" + render.Safe(author) + "'s"
			}
			a.out("%s: %s reply ignored.", shortID(id), who)
			return nil
		},
	}
}

// proposalAuthor is who wrote the reply waiting on the finding with id,
// or "" when none waits or the finding can't be read.
func (a *app) proposalAuthor(ctx context.Context, tr *api.Tenant, id string) string {
	a.forbidden = "read findings"
	f, _, err := tr.Finding(ctx, id)
	a.forbidden = "change findings"
	if err != nil || f.Proposal == nil {
		return ""
	}
	return f.Proposal.AuthorLogin
}
