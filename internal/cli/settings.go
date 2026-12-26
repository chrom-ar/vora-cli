package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

// settingsAnswers is each setting's answer from Vora, as is; one the
// person may not read is null under --json.
type settingsAnswers struct {
	keys   []string
	raw    map[string]json.RawMessage
	fields [][2]string
}

func (s *settingsAnswers) add(key string, raw []byte, lines ...[2]string) {
	if s.raw == nil {
		s.raw = map[string]json.RawMessage{}
	}
	s.keys = append(s.keys, key)
	s.raw[key] = raw
	s.fields = append(s.fields, lines...)
}

func (a *app) printSettings(s *settingsAnswers) error {
	if !a.flags.json {
		for _, f := range s.fields {
			a.out("%-16s %s", f[0], render.Safe(f[1]))
		}
		return nil
	}
	return a.printRaw(s.raw)
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func policyLine(p *api.AcceptancePolicy) [2]string {
	text := "no limit"
	if p.MaxDays != nil {
		text = plural(*p.MaxDays, "day")
	}
	return [2]string{"Max acceptance", text}
}

func sweepLine(s *api.Sweep) [2]string { return [2]string{"Weekly sweep", onOff(s.Enabled)} }

func trustLines(t *api.ReplyTrust) [][2]string {
	authors := "none"
	if len(t.IgnoredAuthors) > 0 {
		authors = strings.Join(t.IgnoredAuthors, ", ")
	}
	return [][2]string{{"Trust replies", onOff(t.Trusted)}, {"Ignored authors", authors}}
}

const outsidersLabel = "Outsiders' PRs"

func outsidersText(ask bool) string {
	if ask {
		return "wait for approval"
	}
	return "scanned at once"
}

// repoLine is a repository's own answer, or inherit, and what applies.
func repoLine(label string, own *bool, effective bool, text func(bool) string) [2]string {
	mine := "inherit"
	if own != nil {
		mine = text(*own)
	}
	return [2]string{label, fmt.Sprintf("%s (applies: %s)", mine, text(effective))}
}

func newSettingsCmd(a *app) *cobra.Command {
	var repo string
	c := &cobra.Command{
		Use:   "settings",
		Short: "How the workspace decides: longest acceptance, weekly sweep, replies, outsiders",
		Long: "Shows the workspace's settings: the longest a risk may stay accepted, whether\n" +
			"Vora rechecks the open findings every week, whether replies in merge request\n" +
			"threads change findings without a person applying them, whose replies are\n" +
			"ignored, and whether pull requests from outside the project wait for approval\n" +
			"in public repositories. With --repo, one repository's own answers about replies\n" +
			"and outsiders.",
		Example: "  vora settings\n  vora settings --repo acme/api\n  vora settings edit --max-acceptance 90 --sweep on",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageError{fmt.Errorf("unknown action %q for settings (use edit, or nothing to show them)", args[0])}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := notEmpty(cmd, "repo"); err != nil {
				return err
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			if repo != "" {
				r, err := a.repositoryFor(ctx, tr, repo, "read settings")
				if err != nil {
					return err
				}
				s, err := readRepoSettings(ctx, tr, r.ID)
				if err != nil {
					return err
				}
				return a.printSettings(s)
			}
			a.forbidden = "read settings"
			s, err := readSettings(ctx, tr)
			if err != nil {
				return err
			}
			return a.printSettings(s)
		},
	}
	c.Flags().StringVar(&repo, "repo", "", "one repository's, by its full name or id")
	c.AddCommand(newSettingsEditCmd(a))
	return c
}

func readRepoSettings(ctx context.Context, tr *api.Tenant, id string) (*settingsAnswers, error) {
	s := &settingsAnswers{}
	t, raw, err := tr.RepoReplyTrust(ctx, id)
	if err != nil {
		return nil, err
	}
	s.add("reply_trust", raw, repoLine("Trust replies", t.Trusted, t.Effective, onOff))
	o, raw, err := tr.RepoOutsiders(ctx, id)
	if err != nil {
		return nil, err
	}
	s.add("outsiders", raw, repoLine(outsidersLabel, o.Ask, o.Effective, outsidersText))
	return s, nil
}

// readSettings reads each setting, and says which the person may not; it
// fails when they may read none.
func readSettings(ctx context.Context, tr *api.Tenant) (*settingsAnswers, error) {
	s := &settingsAnswers{}
	denied := 0
	var refusal error
	take := func(key, label string, read func() ([]byte, [][2]string, error)) error {
		raw, lines, err := read()
		if errors.Is(err, api.ErrForbidden) {
			denied, refusal = denied+1, err
			s.add(key, []byte("null"), [2]string{label, "not allowed"})
			return nil
		}
		if err != nil {
			return err
		}
		s.add(key, raw, lines...)
		return nil
	}
	if err := take("acceptance_policy", "Max acceptance", func() ([]byte, [][2]string, error) {
		p, raw, err := tr.AcceptancePolicy(ctx)
		if err != nil {
			return nil, nil, err
		}
		return raw, [][2]string{policyLine(p)}, nil
	}); err != nil {
		return nil, err
	}
	if err := take("sweep", "Weekly sweep", func() ([]byte, [][2]string, error) {
		w, raw, err := tr.Sweep(ctx)
		if err != nil {
			return nil, nil, err
		}
		return raw, [][2]string{sweepLine(w)}, nil
	}); err != nil {
		return nil, err
	}
	if err := take("reply_trust", "Trust replies", func() ([]byte, [][2]string, error) {
		t, raw, err := tr.ReplyTrust(ctx)
		if err != nil {
			return nil, nil, err
		}
		return raw, trustLines(t), nil
	}); err != nil {
		return nil, err
	}
	if err := take("outsiders", outsidersLabel, func() ([]byte, [][2]string, error) {
		o, raw, err := tr.Outsiders(ctx)
		if err != nil {
			return nil, nil, err
		}
		return raw, [][2]string{{outsidersLabel, outsidersText(o.Ask)}}, nil
	}); err != nil {
		return nil, err
	}
	if denied == len(s.keys) {
		return nil, refusal
	}
	return s, nil
}

// settingsFlags are what settings edit changes.
type settingsFlags struct {
	repo, maxAcceptance, sweep, trust, outsiders string
	ignore, unignore                             []string
}

func newSettingsEditCmd(a *app) *cobra.Command {
	var f settingsFlags
	c := &cobra.Command{
		Use:   "edit",
		Short: "Change the workspace's settings, or one repository's about replies and outsiders",
		Long: "Changes only what's given. --trust-replies on lets the replies of repository\n" +
			"members change findings without a person applying them, and --ask-outsiders\n" +
			"off scans every outsider's pull request at once, those waiting included: both\n" +
			"ask first, unless --yes. With --repo, inherit follows the workspace.",
		Example: "  vora settings edit --max-acceptance 90 --sweep on\n" +
			"  vora settings edit --ignore-author atlantis-bot\n" +
			"  vora settings edit --ask-outsiders on\n" +
			"  vora settings edit --repo acme/api --trust-replies inherit",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cmp.Or(notEmpty(cmd, "repo", "max-acceptance", "sweep", "trust-replies", "ask-outsiders"), f.check()); err != nil {
				return err
			}
			if f.trust == "on" && !a.flags.yes {
				if !a.env.StdinIsTerminal {
					return usageError{errors.New("--trust-replies on needs --yes when it can't ask")}
				}
				where := "every repository that follows the workspace"
				if f.repo != "" {
					where = render.Safe(f.repo)
				}
				if !confirm(a.env.Stdin, a.env.Stderr, fmt.Sprintf("Replies from repository members will change findings in %s without you. Turn it on?", where)) {
					fmt.Fprintln(a.env.Stderr, "Nothing changed.")
					return nil
				}
			}
			if f.outsiders == "off" {
				if ok, err := a.letOutsiders("--ask-outsiders off", f.repo); !ok {
					return err
				}
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			if f.repo != "" {
				return a.editRepo(ctx, tr, &f)
			}
			return a.editSettings(ctx, tr, &f)
		},
	}
	c.Flags().StringVar(&f.repo, "repo", "", "change one repository's, by its full name or id: only --trust-replies and --ask-outsiders")
	c.Flags().StringVar(&f.maxAcceptance, "max-acceptance", "", "the most days a risk may stay accepted, 1 to 3650, or none for no limit")
	c.Flags().StringVar(&f.sweep, "sweep", "", "on or off: recheck the open findings every week")
	c.Flags().StringVar(&f.trust, "trust-replies", "", "on or off (or inherit, with --repo): replies change findings without a person")
	c.Flags().StringVar(&f.outsiders, "ask-outsiders", "", "on or off (or inherit, with --repo): outsiders' pull requests wait for approval")
	c.Flags().StringArrayVar(&f.ignore, "ignore-author", nil, "ignore this login's replies (repeat for several)")
	c.Flags().StringArrayVar(&f.unignore, "unignore-author", nil, "take this login off the ignored ones (repeat for several)")
	return c
}

// letOutsiders asks before outsiders' pull requests stop waiting; not ok
// without an error is a no.
func (a *app) letOutsiders(flag, repo string) (ok bool, err error) {
	if a.flags.yes {
		return true, nil
	}
	if !a.env.StdinIsTerminal {
		return false, usageError{errors.New(flag + " needs --yes when it can't ask")}
	}
	where := "every repository that follows the workspace"
	if repo != "" {
		where = render.Safe(repo)
	}
	if !confirm(a.env.Stdin, a.env.Stderr, fmt.Sprintf("Outsiders' pull requests waiting in %s will be scanned now, and new ones won't wait. Go on?", where)) {
		fmt.Fprintln(a.env.Stderr, "Nothing changed.")
		return false, nil
	}
	return true, nil
}

func (f *settingsFlags) check() error {
	if err := oneOf("sweep", f.sweep, "on", "off"); err != nil {
		return err
	}
	if err := oneOf("trust", f.trust, "on", "off", "inherit"); err != nil {
		return err
	}
	if err := oneOf("ask-outsiders", f.outsiders, "on", "off", "inherit"); err != nil {
		return err
	}
	workspaces := f.maxAcceptance + f.sweep + strings.Join(f.ignore, "") + strings.Join(f.unignore, "")
	switch {
	case f.repo != "" && (f.trust+f.outsiders == "" || workspaces != ""):
		return usageError{errors.New("--repo goes with --trust-replies and --ask-outsiders only: the rest is the workspace's")}
	case f.repo == "" && f.trust == "inherit":
		return usageError{errors.New("--trust-replies inherit goes with --repo")}
	case f.repo == "" && f.outsiders == "inherit":
		return usageError{errors.New("--ask-outsiders inherit goes with --repo")}
	case f.trust+f.outsiders+workspaces == "":
		return usageError{errors.New("edit needs at least one of --max-acceptance, --sweep, --trust-replies, --ask-outsiders, --ignore-author, --unignore-author")}
	}
	_, err := f.maxDays()
	return err
}

// maxDays is --max-acceptance as Vora takes it: nil for none.
func (f *settingsFlags) maxDays() (*int, error) {
	if f.maxAcceptance == "" || f.maxAcceptance == "none" {
		return nil, nil
	}
	n, err := strconv.Atoi(f.maxAcceptance)
	if err != nil || n < 1 || n > 3650 {
		return nil, usageError{errors.New("--max-acceptance takes 1 to 3650 days, or none")}
	}
	return &n, nil
}

// inheritable is a repository's own answer as Vora takes it: nil for
// inherit.
func inheritable(answer string) *bool {
	if answer == "inherit" {
		return nil
	}
	on := answer == "on"
	return &on
}

// inheritLets reports whether following the workspace would let through the
// outsiders' pull requests that wait in a repository.
func inheritLets(ctx context.Context, tr *api.Tenant, repositoryID string) (bool, error) {
	workspace, _, err := tr.Outsiders(ctx)
	if err != nil || workspace.Ask {
		return false, err
	}
	own, _, err := tr.RepoOutsiders(ctx, repositoryID)
	if err != nil {
		return false, err
	}
	return own.Effective, nil
}

func (a *app) editRepo(ctx context.Context, tr *api.Tenant, f *settingsFlags) error {
	r, err := a.repositoryFor(ctx, tr, f.repo, "read settings")
	if err != nil {
		return err
	}
	if f.outsiders == "inherit" && !a.flags.yes {
		lets, err := inheritLets(ctx, tr, r.ID)
		if err != nil {
			return err
		}
		if lets {
			if ok, err := a.letOutsiders("--ask-outsiders inherit, off in this workspace,", f.repo); !ok {
				return err
			}
		}
	}
	a.forbidden = "change settings"
	return a.editing(func(s *settingsAnswers) error {
		if f.trust != "" {
			t, raw, err := tr.SetRepoReplyTrust(ctx, r.ID, inheritable(f.trust))
			if err != nil {
				return err
			}
			s.add("reply_trust", raw, repoLine("Trust replies", t.Trusted, t.Effective, onOff))
		}
		if f.outsiders != "" {
			o, raw, err := tr.SetRepoOutsiders(ctx, r.ID, inheritable(f.outsiders))
			if err != nil {
				return err
			}
			s.add("outsiders", raw, repoLine(outsidersLabel, o.Ask, o.Effective, outsidersText))
		}
		return nil
	})
}

func (a *app) editSettings(ctx context.Context, tr *api.Tenant, f *settingsFlags) error {
	trust, err := a.trustBody(ctx, tr, f)
	if err != nil {
		return err
	}
	return a.editing(func(s *settingsAnswers) error { return a.sendSettings(ctx, tr, f, trust, s) })
}

// editing prints what send changed, one request per setting; when one is
// refused it says which were changed before it.
func (a *app) editing(send func(*settingsAnswers) error) error {
	s := &settingsAnswers{}
	if err := send(s); err != nil {
		if len(s.fields) > 0 {
			var done []string
			for _, line := range s.fields {
				done = append(done, strings.ToLower(line[0])+": "+line[1])
			}
			a.warn("changed before the error: %s", render.Safe(strings.Join(done, "; ")))
		}
		return err
	}
	return a.printSettings(s)
}

func (a *app) sendSettings(ctx context.Context, tr *api.Tenant, f *settingsFlags, trust map[string]any, s *settingsAnswers) error {
	if f.maxAcceptance != "" {
		days, err := f.maxDays()
		if err != nil {
			return err
		}
		a.forbidden = "change rules"
		p, raw, err := tr.SetAcceptancePolicy(ctx, days)
		if err != nil {
			return err
		}
		s.add("acceptance_policy", raw, policyLine(p))
	}
	a.forbidden = "change settings"
	if f.sweep != "" {
		w, raw, err := tr.SetSweep(ctx, f.sweep == "on")
		if err != nil {
			return err
		}
		s.add("sweep", raw, sweepLine(w))
	}
	if len(trust) > 0 {
		t, raw, err := tr.SetReplyTrust(ctx, trust)
		if err != nil {
			return err
		}
		s.add("reply_trust", raw, trustLines(t)...)
	}
	if f.outsiders != "" {
		o, raw, err := tr.SetOutsiders(ctx, f.outsiders == "on")
		if err != nil {
			return err
		}
		s.add("outsiders", raw, [2]string{outsidersLabel, outsidersText(o.Ask)})
	}
	return nil
}

// trustBody is what to send about replies: the trust asked for and, when
// authors are named, the whole list of ignored ones.
func (a *app) trustBody(ctx context.Context, tr *api.Tenant, f *settingsFlags) (map[string]any, error) {
	body := map[string]any{}
	if f.trust != "" {
		body["trusted"] = f.trust == "on"
	}
	if len(f.ignore)+len(f.unignore) == 0 {
		return body, nil
	}
	a.forbidden = "read settings"
	t, _, err := tr.ReplyTrust(ctx)
	if err != nil {
		return nil, err
	}
	body["ignored_authors"], err = authorsAfter(t.IgnoredAuthors, f.ignore, f.unignore)
	return body, err
}

// login is an author as Vora keeps one: no @, lowercase.
func login(s string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "@"))
}

// authorsAfter is current without remove and with add.
func authorsAfter(current, add, remove []string) ([]string, error) {
	authors := append([]string{}, current...)
	for _, r := range remove {
		i := slices.IndexFunc(authors, func(x string) bool { return login(x) == login(r) })
		if i < 0 {
			return nil, usageError{fmt.Errorf("%s isn't ignored", render.Safe(r))}
		}
		authors = slices.Delete(authors, i, i+1)
	}
	for _, name := range add {
		if login(name) == "" {
			return nil, usageError{errors.New("--ignore-author takes a login")}
		}
		if !slices.ContainsFunc(authors, func(x string) bool { return login(x) == login(name) }) {
			authors = append(authors, login(name))
		}
	}
	return authors, nil
}
