package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

func newFindingsExportCmd(a *app) *cobra.Command {
	var f findingFilters
	var format, file string
	c := &cobra.Command{
		Use:   "export",
		Short: "Every finding the filters match, as CSV or JSON",
		Long: "Writes every finding the filters match, newest first, without pages: the\n" +
			"open ones unless --status says, as findings list. One export holds up to\n" +
			"10,000 findings.",
		Example: "  vora findings export -o findings.csv\n" +
			"  vora findings export --status all --repo acme/api --format json -o api.json",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.flags.json {
				if cmd.Flags().Changed("format") && format != "json" {
					return usageError{errors.New("--json is --format json: leave one out")}
				}
				format = "json"
			}
			if format == "" {
				return usageError{errors.New("--format takes csv or json")}
			}
			if err := oneOf("format", format, "csv", "json"); err != nil {
				return err
			}
			tr, query, err := f.query(cmd, a)
			if err != nil {
				return err
			}
			query["format"] = []string{format}
			mediaType := map[string]string{"csv": "text/csv", "json": "application/json"}[format]
			export := func(w io.Writer) error {
				return tr.Client.Stream(cmd.Context(), tr.Path("/findings/export"), query, mediaType, w)
			}
			if file == "" || file == "-" {
				return a.toStdout(export)
			}
			if err := writeFile(file, export); err != nil {
				return err
			}
			a.progress("Wrote %s", file)
			return nil
		},
	}
	f.add(c)
	c.Flags().StringVar(&format, "format", "csv", "csv or json")
	c.Flags().StringVarP(&file, "output", "o", "", "the file to write, replaced if it exists; - is stdout")
	return c
}

// toStdout runs write on stdout: the bytes as they come to a file or a
// pipe, made safe on a terminal.
func (a *app) toStdout(write func(io.Writer) error) error {
	if !a.env.StdoutIsTerminal {
		return write(a.env.Stdout)
	}
	w := &safeWriter{w: a.env.Stdout}
	return errors.Join(write(w), w.flush())
}

// safeWriter writes text through render.SafeText, holding back what a
// write may have split: a character, or a CRLF.
type safeWriter struct {
	w    io.Writer
	held []byte
}

func (s *safeWriter) Write(b []byte) (int, error) {
	text := append(s.held, b...)
	cut := len(text)
	for back := 1; back <= min(utf8.UTFMax, len(text)); back++ {
		if utf8.RuneStart(text[len(text)-back]) {
			if !utf8.FullRune(text[len(text)-back:]) {
				cut = len(text) - back
			}
			break
		}
	}
	if bytes.HasSuffix(text[:cut], []byte("\r")) {
		cut--
	}
	s.held = bytes.Clone(text[cut:])
	_, err := io.WriteString(s.w, render.SafeText(string(text[:cut])))
	return len(b), err
}

func (s *safeWriter) flush() error {
	_, err := io.WriteString(s.w, render.SafeText(string(s.held)))
	s.held = nil
	return err
}

// writeFile puts what write writes at path, readable only by you, once it
// is whole: until then, and if it fails, path stays as it was. A link is
// followed; a device or a pipe is written to directly.
func writeFile(path string, write func(io.Writer) error) (err error) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if fi, err := os.Stat(path); err == nil && !fi.Mode().IsRegular() {
		return writeInto(path, write)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".vora-*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := write(tmp); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

func writeInto(path string, write func(io.Writer) error) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0) //nolint:gosec // The file the person named.
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return errors.Join(write(f), f.Close())
}

// tooMany says how far over the most a request takes it was.
func tooMany(e *api.Error) string {
	return fmt.Sprintf("%d findings match and one export holds %d: narrow it with --repo, --severity or --since", e.Count, e.Limit)
}
