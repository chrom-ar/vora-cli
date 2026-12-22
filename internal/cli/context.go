package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

func newContextCmd(a *app) *cobra.Command {
	return group("context", "What the reviewers are told before they read the code",
		"  vora context show\n  vora context edit --file .vora/context.md\n  vora context show --repo acme/api",
		newContextShowCmd(a), newContextEditCmd(a))
}

func newContextShowCmd(a *app) *cobra.Command {
	var repo string
	c := &cobra.Command{
		Use:     "show",
		Short:   "The workspace's context, or a repository's with --repo",
		Example: "  vora context show\n  vora context show --repo acme/api --json",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			if repo == "" {
				a.forbidden = "read rules"
				c, raw, err := tr.Context(ctx)
				if err != nil {
					return err
				}
				if a.flags.json {
					return a.printJSON(raw)
				}
				a.printWorkspaceContext(c)
				return nil
			}
			r, err := a.repositoryFor(ctx, tr, repo, "read rules")
			if err != nil {
				return err
			}
			c, raw, err := tr.RepoContext(ctx, r.ID)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.printRepoContext(r.FullName, c)
			return nil
		},
	}
	c.Flags().StringVar(&repo, "repo", "", "one repository's context, by its full name or id")
	return c
}

func (a *app) contextText(title string, text *string) {
	a.out("%s", render.Safe(title))
	if text == nil || *text == "" {
		a.out("none")
		return
	}
	a.out("%s", render.SafeText(*text))
}

func (a *app) printWorkspaceContext(c *api.WorkspaceContext) {
	a.contextText("Context", c.Context)
	a.out("\nFiles")
	if len(c.Paths) == 0 {
		a.out("none")
	}
	for _, p := range c.Paths {
		a.out("  %s", render.Safe(p))
	}
}

func (a *app) printRepoContext(name string, c *api.RepoContext) {
	a.contextText("Context for "+name, c.Context)
	inherits := "no"
	if c.Inherit {
		inherits = "yes"
	}
	a.out("\nInherits the workspace's: %s", inherits)
	u := c.LastUsed
	if u == nil {
		a.out("Last scan: none yet")
		return
	}
	if !u.Applied {
		a.out("Last scan: not applied (a private scan)")
	} else {
		a.out("Last scan: applied, %s dismissed", plural(u.Dismissed, "finding"))
	}
	rows := make([][]string, 0, len(u.Layers))
	for _, l := range u.Layers {
		what := l.Path
		if l.Error != "" {
			what = l.Error
		}
		id := l.Commit
		if id == "" {
			id = l.Fingerprint
		}
		truncated := ""
		if l.Truncated {
			truncated = "truncated"
		}
		rows = append(rows, []string{"  " + l.Source, what, shortID(id), truncated})
	}
	for _, line := range strings.Split(trimTable(render.Table([]string{"", "", "", ""}, rows)), "\n")[1:] {
		a.out("%s", line)
	}
}

func newContextEditCmd(a *app) *cobra.Command {
	var repo, text, file string
	var paths []string
	var clear, inherit, noInherit bool
	c := &cobra.Command{
		Use:   "edit",
		Short: "Change the workspace's context, or a repository's with --repo",
		Long: "Sends only what's given. The text comes from --text, --file (- reads\n" +
			"stdin) or --clear; --paths are the files read from every repository's\n" +
			"default branch (the workspace's only); --inherit or --no-inherit say\n" +
			"whether a repository's scans also get the workspace's text.",
		Example: "  vora context edit --file .vora/context.md\n" +
			"  vora context edit --paths .vora/context.md,docs/security.md\n" +
			"  vora context edit --repo acme/api --text 'The /internal routes are private' --no-inherit",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := notEmpty(cmd, "repo"); err != nil {
				return err
			}
			changed := cmd.Flags().Changed
			body := map[string]any{}
			switch n := countTrue(changed("text"), changed("file"), clear); {
			case n > 1:
				return usageError{errors.New("give one of --text, --file and --clear")}
			case changed("text"):
				if strings.TrimSpace(text) == "" {
					return errEmptyText
				}
				body["context"] = text
			case changed("file"):
				t, err := a.readText(file)
				if err != nil {
					return err
				}
				if strings.TrimSpace(t) == "" {
					return errEmptyText
				}
				body["context"] = t
			case clear:
				body["context"] = nil
			}
			if changed("paths") {
				if repo != "" {
					return usageError{errors.New("--paths is the workspace's: leave out --repo")}
				}
				body["paths"] = nonEmpty(paths)
			}
			if inherit || noInherit {
				if repo == "" || inherit && noInherit {
					return usageError{errors.New("--inherit and --no-inherit go with --repo, one of them")}
				}
				body["inherit"] = inherit
			}
			if len(body) == 0 {
				return usageError{errors.New("edit needs at least one of --text, --file, --clear, --paths, --inherit, --no-inherit")}
			}
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			var raw []byte
			suffix := ""
			if repo == "" {
				a.forbidden = "change rules"
				_, raw, err = tr.SetContext(ctx, body)
			} else {
				r, rerr := a.repositoryFor(ctx, tr, repo, "change rules")
				if rerr != nil {
					return rerr
				}
				suffix = " for " + render.Safe(r.FullName)
				_, raw, err = tr.SetRepoContext(ctx, r.ID, body)
			}
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.out("Context changed%s.", suffix)
			return nil
		},
	}
	c.Flags().StringVar(&repo, "repo", "", "one repository's context, by its full name or id")
	c.Flags().StringVar(&text, "text", "", "the text, up to 16,000 characters")
	c.Flags().StringVar(&file, "file", "", "the text from a file; - reads stdin")
	c.Flags().BoolVar(&clear, "clear", false, "remove the text")
	c.Flags().StringSliceVar(&paths, "paths", nil, "the files read from every repository's default branch, a comma list (at most 10); empty clears them")
	c.Flags().BoolVar(&inherit, "inherit", false, "with --repo: its scans get the workspace's text too")
	c.Flags().BoolVar(&noInherit, "no-inherit", false, "with --repo: its scans leave the workspace's text out")
	return c
}

var errEmptyText = usageError{errors.New("the text is empty: use --clear to remove it")}

// readText is the file's text (stdin for -), trailing newlines dropped.
func (a *app) readText(file string) (string, error) {
	var b []byte
	var err error
	if file == "-" {
		b, err = io.ReadAll(a.env.Stdin)
	} else {
		b, err = os.ReadFile(file) //nolint:gosec // The file the person named.
	}
	if err != nil {
		return "", fmt.Errorf("reading the text: %w", err)
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

func countTrue(bs ...bool) int {
	n := 0
	for _, b := range bs {
		if b {
			n++
		}
	}
	return n
}

// nonEmpty is ss without blank items, never nil.
func nonEmpty(ss []string) []string {
	out := []string{}
	for _, s := range ss {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
