// Command vora is the command-line client for Vora. It only wires the
// real environment into internal/cli and exits with the code it returns.
package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/chrom-ar/vora-cli/internal/auth"
	"github.com/chrom-ar/vora-cli/internal/cli"
	"golang.org/x/term"
)

// Stamped at build time with -ldflags "-X main.version=...".
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	os.Exit(run(os.Args[1:], deps{
		keyring:     auth.SystemKeyring{},
		openBrowser: cli.OpenBrowser,
		hostname:    os.Hostname,
		configDir:   os.UserConfigDir,
		cacheDir:    os.UserCacheDir,
		location:    time.Local,
	}))
}

// deps are the parts of the machine that tests replace.
type deps struct {
	keyring     auth.Keyring
	openBrowser func(url string) error
	hostname    func() (string, error)
	configDir   func() (string, error)
	cacheDir    func() (string, error)
	location    *time.Location
	now         func() time.Time
	// sleep waits between retries and polls; nil is the real wait.
	sleep func(context.Context, time.Duration) error
}

func run(args []string, d deps) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	configDir, err := d.configDir()
	if err != nil {
		configDir = "" // Commands that need it say so.
	}
	cacheDir, err := d.cacheDir()
	if err != nil {
		cacheDir = "" // No update notice.
	}
	now := d.now
	if now == nil {
		now = time.Now
	}
	return cli.Run(ctx, args, cli.Env{
		Stdout:           os.Stdout,
		Stderr:           os.Stderr,
		Stdin:            os.Stdin,
		Getenv:           os.Getenv,
		Build:            cli.Build{Version: version, Commit: commit, Date: date},
		ConfigDir:        configDir,
		Keyring:          d.keyring,
		OpenBrowser:      d.openBrowser,
		Hostname:         d.hostname,
		HTTPClient:       &http.Client{},
		Now:              now,
		StdoutIsTerminal: term.IsTerminal(int(os.Stdout.Fd())),
		StderrIsTerminal: term.IsTerminal(int(os.Stderr.Fd())),
		StdinIsTerminal:  term.IsTerminal(int(os.Stdin.Fd())),
		CacheDir:         cacheDir,
		Executable:       executable(),
		Sleep:            d.sleep,
		Location:         d.location,
	})
}

// executable is vora's own path with symlinks resolved, or "".
func executable() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved
	}
	return exe
}
