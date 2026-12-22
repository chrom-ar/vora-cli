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
	raw, err := json.Marshal(s.raw)
	if err != nil {
		return err
	}
	return a.printJSON(raw)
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

func newSettingsCmd(a *app) *cobra.Command {
	var repo string
	c := &cobra.Command{
		Use:   "settings",
		Short: "How the workspace decides: longest acceptance, weekly sweep, trusted replies",
		Long: "Shows the workspace's settings: the longest a risk may stay accepted, whether\n" +
			"Vora rechecks the open findings every week, whether replies in merge request\n" +
			"threads change findings without a person applying them, and whose replies are\n" +
			"ignored. With --repo, one repository's own answer about replies.",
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
				t, raw, err := tr.RepoReplyTrust(ctx, r.ID)
				if err != nil {
					return err
				}
				return a.printRepoTrust(t, raw)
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

func (a *app) printRepoTrust(t *api.RepoReplyTrust, raw []byte) error {
	if a.flags.json {
		return a.printJSON(raw)
	}
	own := "inherit"
	if t.Trusted != nil {
		own = onOff(*t.Trusted)
	}
	a.out("%-16s %s (applies: %s)", "Trust replies", own, onOff(t.Effective))
	return nil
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
	if denied == len(s.keys) {
		return nil, refusal
	}
	return s, nil
}

// settingsFlags are what settings edit changes.
type settingsFlags struct {
	repo, maxAcceptance, sweep, trust string
	ignore, unignore                  []string
}

func newSettingsEditCmd(a *app) *cobra.Command {
	var f settingsFlags
	c := &cobra.Command{
		Use:   "edit",
		Short: "Change the workspace's settings, or whether one repository's replies are trusted",
		Long: "Changes only what's given. --trust-replies on lets the replies of repository\n" +
			"members change findings without a person applying them: it asks first,\n" +
			"unless --yes. With --repo, inherit follows the workspace.",
		Example: "  vora settings edit --max-acceptance 90 --sweep on\n" +
			"  vora settings edit --ignore-author atlantis-bot\n" +
			"  vora settings edit --repo acme/api --trust-replies inherit",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cmp.Or(notEmpty(cmd, "repo", "max-acceptance", "sweep", "trust-replies"), f.check()); err != nil {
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
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			if f.repo != "" {
				return a.editRepoTrust(ctx, tr, &f)
			}
			return a.editSettings(ctx, tr, &f)
		},
	}
	c.Flags().StringVar(&f.repo, "repo", "", "change one repository's, by its full name or id: only --trust-replies")
	c.Flags().StringVar(&f.maxAcceptance, "max-acceptance", "", "the most days a risk may stay accepted, 1 to 3650, or none for no limit")
	c.Flags().StringVar(&f.sweep, "sweep", "", "on or off: recheck the open findings every week")
	c.Flags().StringVar(&f.trust, "trust-replies", "", "on or off (or inherit, with --repo): replies change findings without a person")
	c.Flags().StringArrayVar(&f.ignore, "ignore-author", nil, "ignore this login's replies (repeat for several)")
	c.Flags().StringArrayVar(&f.unignore, "unignore-author", nil, "take this login off the ignored ones (repeat for several)")
	return c
}

func (f *settingsFlags) check() error {
	if err := oneOf("sweep", f.sweep, "on", "off"); err != nil {
		return err
	}
	if err := oneOf("trust", f.trust, "on", "off", "inherit"); err != nil {
		return err
	}
	workspaces := f.maxAcceptance + f.sweep + strings.Join(f.ignore, "") + strings.Join(f.unignore, "")
	switch {
	case f.repo != "" && (f.trust == "" || workspaces != ""):
		return usageError{errors.New("--repo goes with --trust-replies only: the rest is the workspace's")}
	case f.repo == "" && f.trust == "inherit":
		return usageError{errors.New("--trust-replies inherit goes with --repo")}
	case f.trust+workspaces == "":
		return usageError{errors.New("edit needs at least one of --max-acceptance, --sweep, --trust-replies, --ignore-author, --unignore-author")}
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

func (a *app) editRepoTrust(ctx context.Context, tr *api.Tenant, f *settingsFlags) error {
	r, err := a.repositoryFor(ctx, tr, f.repo, "change settings")
	if err != nil {
		return err
	}
	var trusted *bool
	if f.trust != "inherit" {
		on := f.trust == "on"
		trusted = &on
	}
	t, raw, err := tr.SetRepoReplyTrust(ctx, r.ID, trusted)
	if err != nil {
		return err
	}
	return a.printRepoTrust(t, raw)
}

// editSettings makes one request per setting; when one is refused it says
// which were changed before it.
func (a *app) editSettings(ctx context.Context, tr *api.Tenant, f *settingsFlags) error {
	trust, err := a.trustBody(ctx, tr, f)
	if err != nil {
		return err
	}
	s := &settingsAnswers{}
	if err := a.sendSettings(ctx, tr, f, trust, s); err != nil {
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
