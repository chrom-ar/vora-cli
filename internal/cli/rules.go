package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/channel"
	"github.com/chrom-ar/vora-cli/internal/follow"
	"github.com/chrom-ar/vora-cli/internal/render"
)

// ruleKinds are the CLI's names for Vora's rule kinds.
var ruleKinds = map[string]string{"prose": "prose", "file-glob": "file_glob", "anchor": "exact_anchor"}

var ruleIDRe = regexp.MustCompile(`^[0-9a-fA-F]{8}[0-9a-fA-F-]{0,28}$`)

func newRulesCmd(a *app) *cobra.Command {
	return group("rules", "What Vora is told is on purpose, for the workspace or one repository",
		"  vora rules list\n  vora rules create prose 'Image tags are immutable in our ECR'",
		newRulesListCmd(a), newRulesShowCmd(a), newRulesCreateCmd(a), newRulesEditCmd(a), newRulesRetireCmd(a),
		newRulesActivateCmd(a), newRulesExcludeCmd(a), newRulesIncludeCmd(a), newRulesPreviewCmd(a))
}

// ruleKind is Vora's name for one of the CLI's rule kinds.
func ruleKind(kind string) (string, error) {
	if k, ok := ruleKinds[kind]; ok {
		return k, nil
	}
	return "", usageError{fmt.Errorf("%q isn't a kind of rule: prose, file-glob, anchor", kind)}
}

// kindName is the CLI's name for one of Vora's rule kinds.
func kindName(kind string) string {
	for name, k := range ruleKinds {
		if k == kind {
			return name
		}
	}
	return kind
}

func ruleRef(id string) (string, error) {
	if !ruleIDRe.MatchString(id) {
		return "", usageError{fmt.Errorf("%q isn't a rule: give its id or its first 8 or more characters", id)}
	}
	return strings.ToLower(id), nil
}

func newRulesListCmd(a *app) *cobra.Command {
	var l listFlags
	var status, scope, kind, repo, forRepo, profile string
	c := &cobra.Command{
		Use:   "list",
		Short: "The workspace's rules, newest first: the active ones unless --status says",
		Example: "  vora rules list\n  vora rules list --status proposed\n" +
			"  vora rules list --for acme/api --json",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if forRepo != "" {
				for _, f := range []string{"status", "scope", "kind", "repo", "limit", "cursor", "all"} {
					if cmd.Flags().Changed(f) {
						return usageError{errors.New("--for can't be combined with other filters or paging")}
					}
				}
			}
			if err := oneOf("status", status, "active", "proposed", "retired"); err != nil {
				return err
			}
			if err := oneOf("scope", scope, "workspace", "repository", "profile", "all"); err != nil {
				return err
			}
			if profile != "" && scope != "" && scope != "profile" {
				return usageError{errors.New("--profile lists a profile's rules: leave out --scope")}
			}
			q := api.Query{"status": {status}, "scope": {scope}}
			if kind != "" {
				k, err := ruleKind(kind)
				if err != nil {
					return err
				}
				q["kind"] = []string{k}
			}
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			if profile != "" {
				a.forbidden = "read profiles"
				p, err := a.profileID(ctx, tr, profile)
				if err != nil {
					return err
				}
				q["scope"], q["profile_id"] = []string{"profile"}, []string{p.ID}
			}
			a.forbidden = "read rules"
			for key, name := range map[string]string{"repository_id": repo, "effective_for": forRepo} {
				if name == "" {
					continue
				}
				r, err := a.repository(ctx, tr, name)
				if err != nil {
					return err
				}
				q[key] = []string{r.ID}
			}
			empty := "No rules."
			if status != "" {
				empty = "No " + status + " rules."
			}
			return printList(ctx, a, tr, "/rules", q, &l, ruleTable, empty)
		},
	}
	l.add(c)
	c.Flags().StringVar(&status, "status", "", "active (Vora's default), proposed or retired")
	c.Flags().StringVar(&scope, "scope", "", "workspace (those every repository inherits), repository (a repository's own), profile (a profile's) or all (the default)")
	c.Flags().StringVar(&kind, "kind", "", "prose, file-glob or anchor")
	c.Flags().StringVar(&repo, "repo", "", "only one repository's own rules, by its full name or id")
	c.Flags().StringVar(&profile, "profile", "", "only one profile's rules, by its name or id (it needs leave to read profiles)")
	c.Flags().StringVar(&forRepo, "for", "", "every active rule that applies to a repository, its own and inherited, by its full name or id")
	return c
}

func ruleTable(rs []api.Rule) string {
	rows := make([][]string, 0, len(rs))
	for _, r := range rs {
		rows = append(rows, []string{shortID(r.ID), kindName(r.Kind), r.Status, ruleWhere(&r),
			strconv.Itoa(r.ResolvedCount), r.Text()})
	}
	return trimTable(render.Table([]string{"RULE", "KIND", "STATUS", "WHERE", "RESOLVED", "RULE TEXT"}, rows))
}

func ruleWhere(r *api.Rule) string {
	switch {
	case r.Repository != nil:
		return r.Repository.FullName
	case r.ProfileID != "":
		return "profile"
	}
	return "workspace"
}

func newRulesShowCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "show <id>",
		Short:   "One rule in full",
		Example: "  vora rules show 5e1a2b3c\n  vora rules show 5e1a2b3c --json",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := ruleRef(args[0])
			if err != nil {
				return err
			}
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			a.forbidden = "read rules"
			r, raw, err := tr.Rule(cmd.Context(), id)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.printRule(r, a.profileName(cmd.Context(), tr, r.ProfileID))
			return nil
		},
	}
}

// profileName is the name of the profile with id, or id itself when the
// profiles can't be read.
func (a *app) profileName(ctx context.Context, tr *api.Tenant, id string) string {
	if id == "" {
		return ""
	}
	ps, _, err := tr.Profiles(ctx)
	if err != nil {
		return id
	}
	if p := matchProfile(ps, id); p != nil {
		return p.Name
	}
	return id
}

func (a *app) printRule(r *api.Rule, profile string) {
	a.out("Rule %s: %s", shortID(r.ID), render.Safe(r.Text()))
	var lines, version, supersedes, retired, off string
	if r.LineStart != nil {
		lines = strconv.Itoa(*r.LineStart)
		if r.LineEnd != nil && *r.LineEnd != *r.LineStart {
			lines += "-" + strconv.Itoa(*r.LineEnd)
		}
	}
	if r.Version > 0 {
		version = strconv.Itoa(r.Version)
	}
	if r.SupersedesRuleID != "" {
		supersedes = shortID(r.SupersedesRuleID)
	}
	if r.RetiredAt != "" {
		retired = a.stamp(r.RetiredAt)
		if r.RetiredReason != "" {
			retired += ": " + r.RetiredReason
		}
	}
	names := make([]string, 0, len(r.ExcludedIn))
	for _, repo := range r.ExcludedIn {
		names = append(names, repo.FullName)
	}
	off = strings.Join(names, ", ")
	a.fields([][2]string{
		{"Kind", kindName(r.Kind)}, {"Status", r.Status}, {"Where", ruleWhere(r)}, {"Profile", profile}, {"Preview", previewText(r.Preview)},
		{"Statement", r.Statement}, {"Category", r.Category}, {"File glob", r.FileGlob},
		{"File", r.FilePath}, {"Lines", lines}, {"Reason", r.Reason}, {"Proposed by", r.ProposedBy},
		{"Version", version}, {"Supersedes", supersedes}, {"Activated", a.stamp(r.ActivatedAt)},
		{"Retired", retired}, {"Resolved", strconv.Itoa(r.ResolvedCount)}, {"Switched off", off},
		{"URL", r.WebURL},
	})
}

func (a *app) stamp(t string) string { return render.Time(t, a.loc(), "2 Jan 2006 15:04") }

// parseAnchor reads path:line or path:first-last, split at the last colon.
func parseAnchor(s string) (path string, start, end int, err error) {
	bad := usageError{fmt.Errorf("%q isn't a place in the code: give path:line or path:first-last", s)}
	i := strings.LastIndex(s, ":")
	if i < 1 {
		return "", 0, 0, bad
	}
	path, lines := s[:i], s[i+1:]
	first, last, ranged := strings.Cut(lines, "-")
	if start, err = strconv.Atoi(first); err != nil || start < 1 {
		return "", 0, 0, bad
	}
	end = start
	if ranged {
		if end, err = strconv.Atoi(last); err != nil || end < start {
			return "", 0, 0, bad
		}
	}
	return path, start, end, nil
}

// ruleWrite is what every rule write shares: read the id, ask Vora, and
// print the line saying what happened and the rule's URL (or Vora's
// answer as is under --json).
func (a *app) ruleWrite(cmd *cobra.Command, ref, forbidden string,
	call func(ctx context.Context, tr *api.Tenant, id string) (*api.Rule, []byte, error),
	said func(r *api.Rule, id string) string,
) error {
	id := ""
	if ref != "" {
		var err error
		if id, err = ruleRef(ref); err != nil {
			return err
		}
	}
	tr, err := a.inWorkspace(cmd.Context())
	if err != nil {
		return err
	}
	a.forbidden = forbidden
	r, raw, err := call(cmd.Context(), tr, id)
	if err != nil {
		return err
	}
	if a.flags.json {
		return a.printJSON(raw)
	}
	a.out("%s", said(r, id))
	a.fields([][2]string{{"URL", r.WebURL}})
	return nil
}

// ruleFields are the flags of a rule's fields, as create and edit take
// them; which fit depends on the kind.
type ruleFields struct {
	category, fileGlob, reason string
}

func (f *ruleFields) add(c *cobra.Command) {
	c.Flags().StringVar(&f.category, "category", "", "prose and anchor rules: only findings of this category")
	c.Flags().StringVar(&f.fileGlob, "file-glob", "", "prose rules: only files matching this glob")
	c.Flags().StringVar(&f.reason, "reason", "", "file-glob rules: why those files are on purpose")
}

// fit refuses the flags given that don't fit kind (Vora's name).
func (f *ruleFields) fit(cmd *cobra.Command, kind string) error {
	fits := map[string][]string{"prose": {"category", "file-glob"}, "file_glob": {"reason"}, "exact_anchor": {"category"}}[kind]
	for flag, kinds := range map[string]string{"category": "prose and anchor rules", "file-glob": "prose rules", "reason": "file-glob rules"} {
		if cmd.Flags().Changed(flag) && !slices.Contains(fits, flag) {
			return usageError{fmt.Errorf("--%s is for %s", flag, kinds)}
		}
	}
	return nil
}

func newRulesCreateCmd(a *app) *cobra.Command {
	var f ruleFields
	var repo, profile string
	var preview, wait bool
	c := &cobra.Command{
		Use:   "create <kind> <value>",
		Short: "Write a rule: prose '<statement>', file-glob '<glob>' or anchor <path>:<lines>",
		Long: "Writes an active rule for the workspace, or with --repo for one repository.\n" +
			"A prose rule is a statement, narrowed by --category and --file-glob; a\n" +
			"file-glob rule is a glob and a --reason; an anchor rule is a place in the\n" +
			"code, path:line or path:first-last, narrowed by --category.",
		Example: "  vora rules create prose 'Image tags are immutable in our ECR'\n" +
			"  vora rules create file-glob 'infra/nonprod/**' --reason 'WAF logs are off in nonprod on purpose'\n" +
			"  vora rules create anchor src/app.ts:12-14 --category injection --repo acme/api",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 2 {
				return usageError{errors.New("create needs a kind and its value: vora rules create prose '<statement>'")}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			kind, err := ruleKind(args[0])
			if err != nil {
				return err
			}
			if err := f.fit(cmd, kind); err != nil {
				return err
			}
			if err := notEmpty(cmd, "repo", "profile"); err != nil {
				return err
			}
			if wait && !preview {
				return usageError{errors.New("--wait goes with --preview")}
			}
			body := map[string]any{"kind": kind}
			if preview {
				body["preview"] = true
			}
			switch kind {
			case "prose":
				body["statement"] = args[1]
				putSet(body, "category", f.category)
				putSet(body, "file_glob", f.fileGlob)
			case "file_glob":
				body["file_glob"] = args[1]
				putSet(body, "reason", f.reason)
			case "exact_anchor":
				path, start, end, err := parseAnchor(args[1])
				if err != nil {
					return err
				}
				body["file_path"], body["line_start"], body["line_end"] = path, start, end
				putSet(body, "category", f.category)
			}
			a.jsonLines = wait
			var created *api.Rule
			var tenant *api.Tenant
			err = a.ruleWrite(cmd, "", "write rules", func(ctx context.Context, tr *api.Tenant, _ string) (*api.Rule, []byte, error) {
				tenant = tr
				if repo != "" {
					r, err := a.repositoryFor(ctx, tr, repo, "write rules")
					if err != nil {
						return nil, nil, err
					}
					body["repository_id"] = r.ID
				}
				if profile != "" {
					a.forbidden = "read profiles"
					p, err := a.profileID(ctx, tr, profile)
					if err != nil {
						return nil, nil, err
					}
					a.forbidden = "write rules"
					body["profile_id"] = p.ID
				}
				r, raw, err := tr.CreateRule(ctx, body)
				created = r
				return r, raw, err
			}, func(r *api.Rule, _ string) string {
				if r.Preview != nil && r.Status == "proposed" && wait {
					return fmt.Sprintf("Rule %s proposed; its preview is running.", shortID(r.ID))
				}
				if r.Preview != nil && r.Status == "proposed" {
					return fmt.Sprintf("Rule %s proposed; its preview is running: vora rules preview %s --wait", shortID(r.ID), shortID(r.ID))
				}
				return fmt.Sprintf("Rule %s created: %s", shortID(r.ID), render.Safe(r.Text()))
			})
			if err != nil || !wait {
				return err
			}
			a.forbidden = "read rules"
			return a.waitPreview(cmd.Context(), tenant, created.ID)
		},
	}
	f.add(c)
	c.Flags().StringVar(&repo, "repo", "", "one repository's rule, by its full name or id (default: the workspace's)")
	c.Flags().StringVar(&profile, "profile", "", "a profile's rule, by its name or id: it applies only where the profile reaches")
	c.Flags().BoolVar(&wait, "wait", false, "with --preview: follow the preview live until it's done")
	c.Flags().BoolVar(&preview, "preview", false, "propose it and try it on the open findings first: it resolves none until vora rules activate")
	return c
}

func putSet(body map[string]any, key, value string) {
	if value != "" {
		body[key] = value
	}
}

func newRulesEditCmd(a *app) *cobra.Command {
	var f ruleFields
	var statement string
	c := &cobra.Command{
		Use:   "edit <id>",
		Short: "Change a rule's fields; an empty value clears an optional one",
		Long: "Sends only the flags given. Vora replaces a reworded rule that has already\n" +
			"resolved findings with a new one, and says which.\n" +
			"An anchor rule's place can't change: retire it and create a new one.",
		Example: "  vora rules edit 5e1a2b3c --statement 'Image tags are immutable'\n" +
			"  vora rules edit 5e1a2b3c --category ''",
		Args: oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			for flag, key := range map[string]string{"statement": "statement", "category": "category", "file-glob": "file_glob", "reason": "reason"} {
				if cmd.Flags().Changed(flag) {
					v, _ := cmd.Flags().GetString(flag)
					body[key] = nilIfEmpty(v)
				}
			}
			if len(body) == 0 {
				return usageError{errors.New("edit needs at least one of --statement, --category, --file-glob, --reason")}
			}
			return a.ruleWrite(cmd, args[0], "write rules", func(ctx context.Context, tr *api.Tenant, id string) (*api.Rule, []byte, error) {
				return tr.UpdateRule(ctx, id, body)
			}, func(r *api.Rule, id string) string {
				if strings.HasPrefix(r.ID, id) {
					return fmt.Sprintf("Rule %s changed.", shortID(r.ID))
				}
				return fmt.Sprintf("Rule %s replaces %s.", shortID(r.ID), shortID(cmp.Or(r.SupersedesRuleID, id)))
			})
		},
	}
	f.add(c)
	c.Flags().Lookup("file-glob").Usage = "the glob of a file-glob rule, or the files a prose rule covers"
	c.Flags().StringVar(&statement, "statement", "", "prose rules: what is on purpose")
	return c
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func newRulesRetireCmd(a *app) *cobra.Command {
	var reason string
	c := &cobra.Command{
		Use:     "retire <id>",
		Short:   "Retire a rule: the findings it resolved reopen",
		Example: "  vora rules retire 5e1a2b3c --reason 'Tags are mutable now'",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			if reason == "" {
				return usageError{errors.New("retire needs --reason")}
			}
			return a.ruleWrite(cmd, args[0], "retire rules", func(ctx context.Context, tr *api.Tenant, id string) (*api.Rule, []byte, error) {
				return tr.RetireRule(ctx, id, reason)
			}, func(r *api.Rule, _ string) string {
				return fmt.Sprintf("Rule %s retired: the findings it resolved reopen.", shortID(r.ID))
			})
		},
	}
	c.Flags().StringVar(&reason, "reason", "", "why, in a few words")
	return c
}

func newRulesActivateCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "activate <id>",
		Short:   "Turn on a rule Vora proposed",
		Example: "  vora rules list --status proposed\n  vora rules activate 5e1a2b3c",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.ruleWrite(cmd, args[0], "write rules", func(ctx context.Context, tr *api.Tenant, id string) (*api.Rule, []byte, error) {
				return tr.ActivateRule(ctx, id)
			}, func(r *api.Rule, _ string) string {
				return fmt.Sprintf("Rule %s is %s.", shortID(r.ID), render.Safe(r.Status))
			})
		},
	}
}

func newRulesExcludeCmd(a *app) *cobra.Command {
	var repo, reason string
	c := &cobra.Command{
		Use:     "exclude <id>",
		Short:   "Switch a workspace rule off in one repository",
		Example: "  vora rules exclude 5e1a2b3c --repo acme/api --reason 'Mutable tags here'",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.switchRule(cmd, args[0], repo, "exclude", "off", func(ctx context.Context, tr *api.Tenant, id, repoID string) (*api.Rule, []byte, error) {
				return tr.ExcludeRule(ctx, id, repoID, reason)
			})
		},
	}
	c.Flags().StringVar(&repo, "repo", "", "the repository, by its full name or id")
	c.Flags().StringVar(&reason, "reason", "", "why, in a few words")
	return c
}

func newRulesIncludeCmd(a *app) *cobra.Command {
	var repo string
	c := &cobra.Command{
		Use:     "include <id>",
		Short:   "Switch a workspace rule back on in one repository",
		Example: "  vora rules include 5e1a2b3c --repo acme/api",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.switchRule(cmd, args[0], repo, "include", "on", func(ctx context.Context, tr *api.Tenant, id, repoID string) (*api.Rule, []byte, error) {
				return tr.IncludeRule(ctx, id, repoID)
			})
		},
	}
	c.Flags().StringVar(&repo, "repo", "", "the repository, by its full name or id")
	return c
}

// switchRule is exclude and include: the repository named, then Vora.
func (a *app) switchRule(cmd *cobra.Command, ref, repo, action, onOff string,
	call func(ctx context.Context, tr *api.Tenant, id, repoID string) (*api.Rule, []byte, error),
) error {
	if repo == "" {
		return usageError{fmt.Errorf("%s needs --repo", action)}
	}
	name := repo
	return a.ruleWrite(cmd, ref, "write rules", func(ctx context.Context, tr *api.Tenant, id string) (*api.Rule, []byte, error) {
		repository, err := a.repositoryFor(ctx, tr, repo, "write rules")
		if err != nil {
			return nil, nil, err
		}
		name = cmp.Or(repository.FullName, repo)
		rule, raw, err := call(ctx, tr, id, repository.ID)
		if err == nil && repository.FullName == "" {
			name = cmp.Or(excludedName(rule, repository.ID), name)
		}
		return rule, raw, err
	}, func(r *api.Rule, _ string) string {
		return fmt.Sprintf("Rule %s switched %s in %s.", shortID(r.ID), onOff, render.Safe(name))
	})
}

// repositoryFor finds the repository named, then leaves the forbidden
// hint at what comes next.
func (a *app) repositoryFor(ctx context.Context, tr *api.Tenant, nameOrID, next string) (*api.Repository, error) {
	a.forbidden = "read repositories"
	r, err := a.repository(ctx, tr, nameOrID)
	if err != nil {
		return nil, err
	}
	a.forbidden = next
	return r, nil
}

// excludedName is the full name of the repository with id among those
// that switched r off, or "".
func excludedName(r *api.Rule, id string) string {
	for _, repo := range r.ExcludedIn {
		if repo.ID == id {
			return repo.FullName
		}
	}
	return ""
}

func previewText(p *api.PreviewState) string {
	if p == nil {
		return ""
	}
	if p.State == "done" && !p.Current {
		return p.State + " (for an earlier wording)"
	}
	return p.State
}

// previewLine says what a preview found, or how far it got.
func previewLine(id string, p *api.RulePreview) string {
	var s string
	switch p.State {
	case "done":
		s = fmt.Sprintf("would resolve %d, nearly covers %d (%d judged, %d private skipped)", p.Resolves, p.NearMisses, p.Evaluated, p.PrivateSkipped)
	case "failed":
		s = "failed"
	default:
		s = fmt.Sprintf("%s (%d judged so far)", render.Safe(p.State), p.Evaluated)
	}
	if p.Earlier() {
		s += ", for an earlier wording; a new run is going"
	}
	return fmt.Sprintf("Preview of rule %s: %s.", shortID(id), s)
}

func newRulesPreviewCmd(a *app) *cobra.Command {
	var l listFlags
	var findings string
	var wait bool
	c := &cobra.Command{
		Use:   "preview <id>",
		Short: "What a proposed rule would resolve, judged on the open findings",
		Example: "  vora rules preview 5e1a2b3c\n" +
			"  vora rules preview 5e1a2b3c --wait\n" +
			"  vora rules preview 5e1a2b3c --findings resolves\n" +
			"  vora rules activate 5e1a2b3c   # when it looks right",
		Args: oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := ruleRef(args[0])
			if err != nil {
				return err
			}
			outcome := map[string]string{"resolves": "resolves", "near-misses": "near_misses"}[findings]
			if findings != "" && outcome == "" {
				return unknown("findings", findings, []string{"resolves", "near-misses"})
			}
			if wait && outcome != "" {
				return usageError{errors.New("--wait and --findings: wait first, then list the findings")}
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read rules"
			if outcome != "" {
				return printList(ctx, a, tr, "/rules/"+api.Seg(id)+"/preview/findings", api.Query{"outcome": {outcome}}, &l, findingTable, "None.")
			}
			if wait {
				return a.waitPreview(ctx, tr, id)
			}
			p, raw, err := tr.RulePreview(ctx, id)
			if err != nil {
				return err
			}
			return a.tellPreview(id, p, raw)
		},
	}
	l.add(c)
	c.Flags().StringVar(&findings, "findings", "", "list the findings it would resolve (resolves) or nearly covers (near-misses)")
	c.Flags().BoolVar(&wait, "wait", false, "follow it live until it's done, then say what it found")
	return c
}

// tellPreview prints the preview (Vora's JSON under --json); a failed one
// exits 1.
func (a *app) tellPreview(id string, p *api.RulePreview, raw []byte) error {
	if a.flags.json {
		if err := a.printJSON(raw); err != nil {
			return err
		}
	} else if p.State != "failed" {
		a.out("%s", previewLine(id, p))
	}
	if p.State == "failed" {
		return verdictError{code: "preview_failed", message: "the preview failed: edit the rule to run it again, or ask Vora's support", told: a.flags.json}
	}
	return nil
}

// waitPreview follows rule id's preview on Vora's socket until it ended,
// saying its progress on stderr, then tells it as tellPreview does.
func (a *app) waitPreview(ctx context.Context, tr *api.Tenant, id string) error {
	s, err := a.resolve()
	if err != nil {
		return err
	}
	said := ""
	p, raw, err := follow.Preview(ctx, follow.PreviewOptions{
		Read: func(ctx context.Context) (*api.RulePreview, []byte, error) {
			return tr.RulePreview(ctx, id)
		},
		Proposed: func(ctx context.Context) (bool, error) {
			r, _, err := tr.Rule(ctx, id)
			if err != nil {
				return false, err
			}
			return r.Status == "proposed", nil
		},
		Dial: func(ctx context.Context, onPush func(channel.Push)) (*channel.Conn, error) {
			return channel.Dial(ctx, channel.Options{
				URL: s.url, Token: s.token.Reveal(), UserAgent: a.userAgent(),
				HTTPClient: a.env.HTTPClient, OnPush: onPush,
			})
		},
		URL:   s.url,
		Topic: "rule_preview:" + tr.Org + "/" + tr.Workspace + "/" + id,
		Preview: func(p api.RulePreview) {
			if line := previewLine(id, &p); !p.Over() && line != said {
				said = line
				a.progress("%s", line)
			}
		},
		Reconnecting: func(in time.Duration, cause error) {
			a.progress("The live stream dropped (%s); trying again in %s.", render.Safe(cause.Error()), in)
		},
		RetryingREST: func(in time.Duration, cause error) {
			a.progress("Vora didn't answer (%s); trying again in %s.", render.Safe(cause.Error()), in)
		},
		Sleep: a.env.Sleep,
	})
	if err != nil {
		return err
	}
	if !p.Settled() && !a.flags.json {
		a.out("Preview of rule %s stopped: the rule is no longer proposed (activated or retired).", shortID(id))
		return nil
	}
	return a.tellPreview(id, p, raw)
}
