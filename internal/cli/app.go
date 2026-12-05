package cli

import "fmt"

// app is one run of vora: its environment, global flags, and what it
// worked out along the way.
type app struct {
	env      Env
	flags    globalFlags
	noNotice bool // The command said whether there's a newer vora already.
}

type globalFlags struct {
	url, org, workspace, lang          string
	json, yes, quiet, verbose, noColor bool
}

func (a *app) applyEnvironment() {
	if a.env.Getenv("VORA_DEBUG") == "1" {
		a.flags.verbose = true
	}
	if a.env.Getenv("NO_COLOR") != "" {
		a.flags.noColor = true
	}
}

// printJSON writes Vora's JSON as is.
func (a *app) printJSON(raw []byte) error {
	_, err := fmt.Fprintln(a.env.Stdout, string(raw))
	return err
}

// out writes a result line to stdout.
func (a *app) out(format string, args ...any) { fmt.Fprintf(a.env.Stdout, format+"\n", args...) }

// warn writes a warning to stderr, even with --quiet.
func (a *app) warn(format string, args ...any) {
	fmt.Fprintf(a.env.Stderr, "warning: "+format+"\n", args...)
}
