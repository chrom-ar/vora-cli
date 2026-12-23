// Package cli holds vora's commands: their flags, arguments and
// output. It stays thin: the work is done by the packages it wires
// together.
package cli

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/auth"
	"github.com/chrom-ar/vora-cli/internal/update"
)

// Build describes the binary, as stamped in at build time.
type Build struct {
	Version string
	Commit  string
	Date    string
}

// Env is everything a command may touch outside itself. main fills it
// with the real thing; tests with fakes.
type Env struct {
	Stdout io.Writer
	Stderr io.Writer
	Stdin  io.Reader
	Getenv func(string) string
	Build  Build

	ConfigDir   string       // The platform's user config directory; vora uses ConfigDir/vora.
	Keyring     auth.Keyring // nil: tokens go to a file.
	OpenBrowser func(url string) error
	Hostname    func() (string, error)
	Location    *time.Location // Where times are shown for people; nil is time.Local.
	// Sleep waits between retries and polls; tests make it instant.
	Sleep func(context.Context, time.Duration) error

	HTTPClient *http.Client
	Now        func() time.Time

	StdoutIsTerminal bool
	StderrIsTerminal bool
	StdinIsTerminal  bool // Whether vora can ask a question and read the answer.

	CacheDir  string // The platform's user cache directory; "" disables the update notice.
	UpdateURL string // Where to ask for the latest release; "" is update.LatestURL.
	// Executable is vora's own path, symlinks resolved ("" if unknown):
	// the update notice tells how to upgrade from how it was installed.
	Executable string
	GOOS       string // The operating system; "" is runtime.GOOS.
}

// Run executes the command line args (without the program name) and
// returns the process exit code.
func Run(ctx context.Context, args []string, env Env) int {
	a := &app{env: withDefaults(env)}
	root := newRootCmd(a)
	root.SetArgs(args)
	err := a.whyRevoked(ctx, root.ExecuteContext(ctx))
	if err != nil {
		a.reportError(err)
	}
	a.updateNotice(ctx)
	return exitCode(err)
}

func withDefaults(env Env) Env {
	if env.Stdout == nil {
		env.Stdout = io.Discard
	}
	if env.Stderr == nil {
		env.Stderr = io.Discard
	}
	if env.Stdin == nil {
		env.Stdin = strings.NewReader("")
	}
	if env.Getenv == nil {
		env.Getenv = func(string) string { return "" }
	}
	if env.HTTPClient == nil {
		env.HTTPClient = &http.Client{}
	}
	if env.OpenBrowser == nil {
		env.OpenBrowser = func(string) error { return nil }
	}
	if env.Hostname == nil {
		env.Hostname = func() (string, error) { return "unknown", nil }
	}
	if env.Now == nil {
		env.Now = time.Now
	}
	return env
}

const rootLong = `vora uses Vora from the terminal: the scans of your code and
what they found. For people, their coding agents and CI.

Output is for people by default; --json prints Vora's JSON as is.

Which organization and workspace: --org and --workspace (or VORA_ORG
and VORA_WORKSPACE), else the default from vora use, else the only
one. Credentials: VORA_TOKEN, else the token vora login stored.

Exit codes: 0 done, 1 Vora refused or failed, 2 wrong usage, 3 not
signed in, a rejected or revoked token, or a read-only token asked to
change something; scans follow adds 4: the scan failed or --fail-on
matched; findings fixed exits 4 when the finding is still there.`

func newRootCmd(a *app) *cobra.Command {
	root := &cobra.Command{
		Use:   "vora <command>",
		Short: "Use Vora from the terminal",
		Long:  rootLong,
		Example: "  vora login\n" +
			"  vora orgs list\n" +
			"  vora use acme/api\n" +
			"  vora scans start acme/api --ref master --follow\n" +
			"  vora findings list --severity high\n" +
			"  vora findings show 3f1c9a52 --json",
		Version: fmt.Sprintf("%s (commit %s, built %s)",
			a.env.Build.Version, a.env.Build.Commit, a.env.Build.Date),
		SilenceErrors: true,
		SilenceUsage:  true,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageError{fmt.Errorf("unknown command %q", args[0])}
			}
			return nil
		},
		// No command: the usage, on stderr, as a usage mistake.
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SetOut(a.env.Stderr)
			if err := cmd.Usage(); err != nil {
				return err
			}
			return silentError{ExitUsage}
		},
		PersistentPreRunE: func(*cobra.Command, []string) error {
			a.applyEnvironment()
			return nil
		},
	}
	root.SetVersionTemplate("vora {{.Version}}\n")
	root.SetOut(a.env.Stdout)
	root.SetErr(a.env.Stderr)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return usageError{err}
	})

	f := root.PersistentFlags()
	f.StringVar(&a.flags.url, "url", "", "the Vora to use (or $VORA_URL; default: the last login, else https://app.vora.chrom.ar)")
	f.StringVar(&a.flags.org, "org", "", "the organization (or $VORA_ORG)")
	f.StringVar(&a.flags.workspace, "workspace", "", "the workspace (or $VORA_WORKSPACE)")
	f.BoolVar(&a.flags.json, "json", false, "print Vora's JSON as is")
	f.StringVar(&a.flags.lang, "lang", "", "language of Vora's messages: en or es (or $VORA_LANG)")
	f.BoolVarP(&a.flags.yes, "yes", "y", false, "don't ask for confirmation")
	f.BoolVarP(&a.flags.quiet, "quiet", "q", false, "only errors and the essential result")
	f.BoolVarP(&a.flags.verbose, "verbose", "v", false, "requests and timings on stderr (or $VORA_DEBUG=1)")
	f.BoolVar(&a.flags.noColor, "no-color", false, "no colours (or $NO_COLOR)")

	root.AddGroup(
		&cobra.Group{ID: "start", Title: "Signing in:"},
		&cobra.Group{ID: "places", Title: "Organizations and workspaces:"},
		&cobra.Group{ID: "work", Title: "Scans and findings:"},
		&cobra.Group{ID: "more", Title: "More:"},
	)
	add := func(group string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			c.GroupID = group
			root.AddCommand(c)
		}
	}
	add("start", newLoginCmd(a), newLogoutCmd(a), newWhoamiCmd(a), newUseCmd(a))
	add("places", newOrgsCmd(a), newWorkspacesCmd(a))
	add("work", newReposCmd(a), newScansCmd(a), newFindingsCmd(a), newGroupsCmd(a), newRulesCmd(a), newProfilesCmd(a), newContextCmd(a), newSettingsCmd(a), newCredentialsCmd(a), newWebhooksCmd(a), newProverCmd(a))
	add("more", newVersionCmd(a))
	root.SetHelpCommandGroupID("more")
	root.SetCompletionCommandGroupID("more")

	return root
}

// noArgs is cobra.NoArgs as a usage error.
func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usageError{fmt.Errorf("unexpected arguments: %s", strings.Join(args, " "))}
	}
	return nil
}

// updateNotice says, at most once a day, when a newer vora exists:
// only to a person at a terminal, never under --json or in a pipe.
func (a *app) updateNotice(ctx context.Context) {
	if a.noNotice || a.flags.json || !a.env.StdoutIsTerminal || !a.env.StderrIsTerminal ||
		a.env.CacheDir == "" || a.env.Getenv("VORA_NO_UPDATE_NOTIFIER") != "" {
		return
	}
	if n := a.updateChecker().Notice(ctx); n != "" {
		fmt.Fprintf(a.env.Stderr, "\n%s\nUpdate with: %s\n", n, a.upgradeHint())
	}
}

func (a *app) updateChecker() *update.Checker {
	state := ""
	if a.env.CacheDir != "" {
		state = filepath.Join(a.env.CacheDir, "vora", "update.json")
	}
	return &update.Checker{
		Current:   a.env.Build.Version,
		StatePath: state,
		URL:       cmp.Or(a.env.UpdateURL, update.LatestURL),
		HTTP:      a.env.HTTPClient,
		Now:       a.env.Now,
	}
}

// upgradeHint is the command that upgrades vora, by how it was installed.
func (a *app) upgradeHint() string {
	return update.UpgradeHint(update.Install{
		Exe:    a.env.Executable,
		GOOS:   cmp.Or(a.env.GOOS, runtime.GOOS),
		Home:   a.env.Getenv("HOME"),
		GOPATH: a.env.Getenv("GOPATH"),
		GOBIN:  a.env.Getenv("GOBIN"),
		Has: func(p string) bool {
			_, err := os.Stat(p)
			return err == nil
		},
	})
}

// oneArg and optionalArg want one argument, named in usage; optionalArg
// also takes none.
var (
	oneArg      = upToOneArg(1)
	optionalArg = upToOneArg(0)
)

func upToOneArg(minN int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) < minN {
			return usageError{fmt.Errorf("missing arguments: vora %s %s", parentPath(cmd), strings.TrimPrefix(cmd.Use, cmd.Name()+" "))}
		}
		if len(args) > 1 {
			return usageError{fmt.Errorf("unexpected arguments: %s", strings.Join(args[1:], " "))}
		}
		return nil
	}
}

// parentPath is the command's path without "vora".
func parentPath(cmd *cobra.Command) string {
	return strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
}

// group is a command that only holds others: run alone, it says which
// action it needs, as a usage mistake.
func group(use, short, example string, subs ...*cobra.Command) *cobra.Command {
	c := &cobra.Command{
		Use:     use,
		Short:   short,
		Example: example,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageError{fmt.Errorf("unknown action %q for %s (use %s)", args[0], cmd.Name(), actions(cmd))}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return usageError{fmt.Errorf("%s needs an action: %s", cmd.Name(), actions(cmd))}
		},
	}
	c.AddCommand(subs...)
	return c
}

// actions is a command's subcommands' names, comma-separated.
func actions(cmd *cobra.Command) string {
	var names []string
	for _, s := range cmd.Commands() {
		if s.IsAvailableCommand() {
			names = append(names, s.Name())
		}
	}
	return strings.Join(names, ", ")
}

// oneOf is a usage error unless value is one of allowed.
// notEmpty refuses the named flags given with an empty value: an unset
// variable must not read as the flag left out.
func notEmpty(cmd *cobra.Command, names ...string) error {
	for _, name := range names {
		if f := cmd.Flags().Lookup(name); f.Changed && strings.TrimSpace(f.Value.String()) == "" {
			return usageError{fmt.Errorf("--%s is empty", name)}
		}
	}
	return nil
}

func oneOf(what, value string, allowed ...string) error {
	if value == "" || slices.Contains(allowed, value) {
		return nil
	}
	return unknown(what, value, allowed)
}

func unknown(what, value string, allowed []string) error {
	last := len(allowed) - 1
	use := allowed[last]
	if last > 0 {
		use = strings.Join(allowed[:last], ", ") + " or " + use
	}
	return usageError{fmt.Errorf("unknown %s %q: use %s", what, value, use)}
}
