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
	"strings"
	"time"

	"github.com/spf13/cobra"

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

	HTTPClient *http.Client
	Now        func() time.Time

	StdoutIsTerminal bool
	StderrIsTerminal bool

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
	err := root.ExecuteContext(ctx)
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
	if env.Now == nil {
		env.Now = time.Now
	}
	return env
}

const rootLong = `vora uses Vora from the terminal: the scans of your code, what
they found, and following a scan live. For people, their coding
agents and CI.

Output is for people by default; --json prints Vora's JSON as is.

Which organization and workspace: --org and --workspace (or VORA_ORG
and VORA_WORKSPACE). Credentials: VORA_TOKEN, else the token vora
login stored.

Exit codes: 0 done, 1 Vora refused or failed, 2 wrong usage, 3 not
signed in, a rejected or revoked token, or a read-only token asked to
change something.`

func newRootCmd(a *app) *cobra.Command {
	root := &cobra.Command{
		Use:   "vora <command>",
		Short: "Use Vora from the terminal",
		Long:  rootLong,
		Example: "  vora login\n" +
			"  vora scans start acme/api --ref feat/export\n" +
			"  vora scans follow\n" +
			"  vora findings list --severity high\n" +
			"  vora findings show",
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
	f.StringVar(&a.flags.url, "url", "", "the Vora to use (or $VORA_URL; default: https://app.vora.chrom.ar)")
	f.StringVar(&a.flags.org, "org", "", "the organization (or $VORA_ORG)")
	f.StringVar(&a.flags.workspace, "workspace", "", "the workspace (or $VORA_WORKSPACE)")
	f.BoolVar(&a.flags.json, "json", false, "print Vora's JSON as is")
	f.StringVar(&a.flags.lang, "lang", "", "language of Vora's messages: en or es (or $VORA_LANG)")
	f.BoolVarP(&a.flags.yes, "yes", "y", false, "don't ask for confirmation")
	f.BoolVarP(&a.flags.quiet, "quiet", "q", false, "only errors and the essential result")
	f.BoolVarP(&a.flags.verbose, "verbose", "v", false, "requests and timings on stderr (or $VORA_DEBUG=1)")
	f.BoolVar(&a.flags.noColor, "no-color", false, "no colours (or $NO_COLOR)")

	root.AddCommand(newVersionCmd(a))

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
