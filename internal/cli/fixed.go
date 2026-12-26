package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/follow"
	"github.com/chrom-ar/vora-cli/internal/render"
)

var shaRe = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

func newFindingsFixedCmd(a *app) *cobra.Command {
	var ref, sha string
	var wait bool
	var timeout time.Duration
	c := &cobra.Command{
		Use:   "fixed <id|url> (--ref <branch> | --sha <commit>)",
		Short: "Whether a branch or a commit fixed a finding",
		Long: "Asks Vora whether the latest scan of a branch (--ref) or of a commit (--sha)\n" +
			"still reports a repository finding. Exits 0 when it's fixed, 4 when it's still\n" +
			"there, and 1 when that branch or commit hasn't been scanned, is being scanned,\n" +
			"its scan failed, or it didn't review the finding's file, as a scan of a branch\n" +
			"reviews only the files it changes. --wait waits for the scan, until --timeout.",
		Example: "  vora findings fixed 3f1c9a52 --ref fix/shell --wait\n" +
			"  vora findings fixed 3f1c9a52 --sha 5e6f7a8b… --json",
		Args: oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			if (ref == "") == (sha == "") {
				return usageError{errors.New("exactly one of --ref and --sha")}
			}
			if sha != "" && !shaRe.MatchString(sha) {
				return usageError{errors.New("--sha needs a commit's 40 hex characters")}
			}
			if err := checkTimeout(wait, timeout); err != nil {
				return err
			}
			id, err := a.findingRef(args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read findings"
			t := fixedTarget{ref, sha}
			if !wait {
				f, err := tr.Fixed(ctx, id, ref, sha)
				if err != nil {
					return fixedError(err)
				}
				return a.fixedAnswer(f, t)
			}
			f, waitErr := a.waitFixed(ctx, tr, id, t, timeout)
			if f == nil {
				return waitErr
			}
			if err := a.fixedAnswer(f, t); waitErr == nil || err == nil {
				return err
			}
			return waitErr
		},
	}
	c.Flags().StringVar(&ref, "ref", "", "the branch to ask about (not the default branch)")
	c.Flags().StringVar(&sha, "sha", "", "the commit to ask about: its 40 hex characters")
	c.Flags().BoolVar(&wait, "wait", false, "wait until the branch or commit is scanned")
	c.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	return c
}

// waitFixed asks Vora until its answer isn't a wait: it follows a
// running scan live, and asks again every 10 s while there is none. Past
// timeout it returns the last answer and a timeout.
func (a *app) waitFixed(ctx context.Context, tr *api.Tenant, id string, t fixedTarget, timeout time.Duration) (*api.Fixed, error) {
	deadline := a.env.Now().Add(timeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	said := false
	var last *api.Fixed
	ended := "" // The scan last followed to its end.
	for {
		f, err := tr.Fixed(ctx, id, t.ref, t.sha)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil {
				return last, waitTimeout(t.name()+" still not answered", timeout)
			}
			return nil, fixedError(err)
		}
		last = f
		switch f.Verdict {
		case "scanning":
			if f.Scan == nil || a.env.Now().After(deadline) {
				return f, waitTimeout(t.name()+" still being scanned ("+scanOf(f)+")", timeout)
			}
			if f.Scan.ID == ended {
				// Vora hasn't caught up with the end yet.
				if err := a.env.Sleep(ctx, pollEvery); err != nil {
					if ctx.Err() != nil && errors.Is(err, context.DeadlineExceeded) {
						return f, waitTimeout(t.name()+" still being scanned ("+scanOf(f)+")", timeout)
					}
					return nil, err
				}
				continue
			}
			ended = f.Scan.ID
			if _, err := a.liveScan(ctx, tr, f.Scan.ID, a.statusTeller(), func(api.Finding) {}); err != nil && !errors.Is(err, follow.ErrUnconfirmed) {
				if errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil {
					return f, waitTimeout(t.name()+" still being scanned ("+scanOf(f)+")", timeout)
				}
				return nil, err
			}
		case "not_scanned":
			if a.env.Now().After(deadline) {
				return f, waitTimeout(t.name()+" still not scanned", timeout)
			}
			if !said {
				a.progress("Waiting for %s to be scanned…", t.name())
				said = true
			}
			if err := a.env.Sleep(ctx, pollEvery); err != nil {
				if ctx.Err() != nil && errors.Is(err, context.DeadlineExceeded) {
					return f, waitTimeout(t.name()+" still not scanned", timeout)
				}
				return nil, err
			}
		default:
			return f, nil
		}
	}
}

// checkTimeout refuses a --wait that could never wait.
func checkTimeout(wait bool, timeout time.Duration) error {
	if wait && timeout <= 0 {
		return usageError{errors.New("--timeout must be more than 0")}
	}
	return nil
}

// pollEvery is how often a wait asks Vora again when nothing pushes.
const pollEvery = 10 * time.Second

func waitTimeout(what string, after time.Duration) error {
	return verdictError{code: "timeout", message: what + " after " + shortDuration(after)}
}

// shortDuration is d without zero trailing units: 30m, 1h30m, 45s.
func shortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// fixedError makes Vora's refusal of the arguments a usage error.
func fixedError(err error) error {
	var e *api.Error
	if errors.As(err, &e) && e.Code == "invalid" {
		return argsError{err}
	}
	return err
}

// fixedTarget is the branch or the commit asked about.
type fixedTarget struct{ ref, sha string }

// name is the branch, or the commit's first eight characters.
func (t fixedTarget) name() string {
	if t.ref != "" {
		return render.Safe(t.ref)
	}
	return t.sha[:8]
}

// on is "on <branch>" or "at <commit>".
func (t fixedTarget) on() string {
	if t.ref != "" {
		return "on " + t.name()
	}
	return "at " + t.name()
}

// startFlag is how scans start names the target.
func (t fixedTarget) startFlag() string {
	if t.ref != "" {
		return "--ref " + render.Safe(t.ref)
	}
	return "--sha " + t.sha
}

// fixedAnswer prints Vora's verdict (or its JSON) and returns the exit
// it means: nil only for fixed.
func (a *app) fixedAnswer(f *api.Fixed, t fixedTarget) error {
	line := fixedLine(f, t)
	if a.flags.json {
		if err := a.printJSON(f.Raw); err != nil {
			return err
		}
	} else {
		a.out("%s", line)
		if f.Scan != nil {
			a.out("Scan %s of %s, %s.", shortID(f.Scan.ID), shortID(f.Scan.HeadSHA),
				render.Ago(cmp.Or(f.Scan.CompletedAt, f.Scan.StartedAt), a.env.Now()))
		}
	}
	switch f.Verdict {
	case "fixed":
		return nil
	case "present":
		return scanError{code: "present", message: line, told: true}
	}
	return verdictError{code: cmp.Or(render.Safe(f.Verdict), "unknown"), message: line, told: true}
}

func fixedLine(f *api.Fixed, t fixedTarget) string {
	id := shortID(f.Finding.ID)
	switch f.Verdict {
	case "fixed":
		return fmt.Sprintf("%s is fixed %s.", id, t.on())
	case "present":
		if f.Match != nil {
			return fmt.Sprintf("%s is still there %s: %s %s.", id, t.on(), shortID(f.Match.ID), render.Safe(where(*f.Match)))
		}
		return fmt.Sprintf("%s is still there %s.", id, t.on())
	case "not_reviewed":
		return fmt.Sprintf("%s's latest scan doesn't report %s, but it didn't review its file (%s), so it isn't known to be fixed.",
			t.name(), id, render.Safe(f.Finding.FilePath))
	case "not_scanned":
		return fmt.Sprintf("%s hasn't been scanned yet: vora scans start %s %s", t.name(),
			render.Safe(f.Finding.Repository.FullName), t.startFlag())
	case "scanning":
		return fmt.Sprintf("%s is being scanned (%s).", t.name(), scanOf(f))
	case "failed":
		if f.Scan == nil || f.Scan.Error == "" {
			return fmt.Sprintf("%s's latest scan failed (%s). Scan it again.", t.name(), scanOf(f))
		}
		return fmt.Sprintf("%s's latest scan failed (%s): %s Scan it again.", t.name(), scanOf(f), endSentence(render.Safe(f.Scan.Error)))
	}
	return fmt.Sprintf("Vora answered %q about %s %s.", render.Safe(f.Verdict), id, t.on())
}

func scanOf(f *api.Fixed) string {
	if f.Scan == nil {
		return "no scan"
	}
	return shortID(f.Scan.ID)
}

// endSentence ends s with a full stop, unless it has one.
func endSentence(s string) string {
	if s == "" || s[len(s)-1] == '.' {
		return s
	}
	return s + "."
}
