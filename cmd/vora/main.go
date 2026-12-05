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
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	cacheDir, err := os.UserCacheDir()
	if err != nil {
		cacheDir = "" // No update notice.
	}
	return cli.Run(ctx, args, cli.Env{
		Stdout:           os.Stdout,
		Stderr:           os.Stderr,
		Stdin:            os.Stdin,
		Getenv:           os.Getenv,
		Build:            cli.Build{Version: version, Commit: commit, Date: date},
		HTTPClient:       &http.Client{},
		Now:              time.Now,
		StdoutIsTerminal: term.IsTerminal(int(os.Stdout.Fd())),
		StderrIsTerminal: term.IsTerminal(int(os.Stderr.Fd())),
		CacheDir:         cacheDir,
		Executable:       executable(),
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
