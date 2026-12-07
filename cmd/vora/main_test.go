package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/chrom-ar/vora-cli/internal/api/apitest"
	"github.com/rogpeppe/go-internal/testscript"
)

// TestMain makes the test binary also act as vora for the scripts.
// It is main's own wiring with the parts of the machine that tests must
// never touch, or that would make output vary, replaced: no keychain (so
// tokens land in a file under $WORK), no browser (the URL is logged to
// $WORK/browser.log), a fixed hostname and version, no waiting, and a config
// directory under $WORK.
func TestMain(m *testing.M) {
	version = "0.1.0"
	testscript.Main(m, map[string]func(){
		"vora": func() {
			work := os.Getenv("WORK")
			os.Exit(run(os.Args[1:], deps{
				keyring:     noKeyring{},
				openBrowser: logBrowser(filepath.Join(work, "browser.log")),
				hostname:    func() (string, error) { return "laptop", nil },
				configDir:   func() (string, error) { return filepath.Join(work, "config"), nil },
				cacheDir:    func() (string, error) { return filepath.Join(work, "cache"), nil },
				location:    time.UTC,
				now:         func() time.Time { return scriptNow },
				sleep:       func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
			}))
		},
	})
}

// TestScripts runs vora through every script in testdata/script
// against a fake Vora built from the API fixtures, asserting output,
// exit codes and files.
func TestScripts(t *testing.T) {
	testscript.Run(t, testscript.Params{
		Dir: "testdata/script",
		Setup: func(env *testscript.Env) error {
			env.Setenv("HOME", filepath.Join(env.WorkDir, "home"))
			env.Setenv("VORA_NO_UPDATE_NOTIFIER", "1")
			return nil
		},
		Cmds: map[string]func(ts *testscript.TestScript, neg bool, args []string){
			"exits":     exits,
			"fake-vora": fakeVora,
		},
	})
}

// exits runs a program and asserts its exit code:
//
//	exits 2 vora --bogus
//
// stdout and stderr are kept for the stdout and stderr commands.
func exits(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 2 {
		ts.Fatalf("usage: exits <code> <program> [args...]")
	}
	want, err := strconv.Atoi(args[0])
	if err != nil {
		ts.Fatalf("exits: bad code %q", args[0])
	}
	got := 0
	if err := ts.Exec(args[1], args[2:]...); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			ts.Fatalf("exits: running %s: %v", args[1], err)
		}
		got = ee.ExitCode()
	}
	if got != want {
		ts.Fatalf("exit code = %d, want %d", got, want)
	}
}

// fakeVora starts a fake Vora answering with the named fixtures and points
// VORA_URL at it ($URL in scripts):
//
//	fake-vora me.ok orgs.list.ok
func fakeVora(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) == 0 {
		ts.Fatalf("usage: fake-vora <fixture>...")
	}
	st := &scriptT{ts: ts}
	srv := apitest.NewServer(st, args...)
	ts.Setenv("VORA_URL", srv.URL)
	ts.Setenv("URL", srv.URL)
	ts.Defer(st.cleanup)
}

// scriptT adapts a script to what apitest needs. The server's complaints
// arrive from other goroutines, so they are kept, and fail the script at
// the end: a request no fixture answers is never expected.
type scriptT struct {
	ts       *testscript.TestScript
	mu       sync.Mutex
	errs     []string
	cleanups []func()
}

func (s *scriptT) Helper() {}

func (s *scriptT) Errorf(format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errs = append(s.errs, fmt.Sprintf(format, args...))
}

func (s *scriptT) Fatalf(format string, args ...any) { s.ts.Fatalf(format, args...) }

func (s *scriptT) Cleanup(f func()) { s.cleanups = append(s.cleanups, f) }

func (s *scriptT) cleanup() {
	for _, f := range s.cleanups {
		f()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.errs {
		s.ts.Fatalf("fake vora: %s", e)
	}
}

// noKeyring is a machine without a keychain.
type noKeyring struct{}

var errNoKeychain = errors.New("no keychain in tests")

func (noKeyring) Get(string, string) (string, error) { return "", errNoKeychain }
func (noKeyring) Set(string, string, string) error   { return errNoKeychain }
func (noKeyring) Delete(string, string) error        { return errNoKeychain }

// logBrowser "opens" a URL by appending it to a file.
func logBrowser(path string) func(string) error {
	return func(url string) error {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(f, url)
		return errors.Join(err, f.Close())
	}
}

// Scripts run on 5 December 2026, at 12:05 UTC, five minutes after the
// fixtures were recorded.
var scriptNow = time.Date(2026, 12, 5, 12, 5, 0, 0, time.UTC)
