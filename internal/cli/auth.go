package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/auth"
	"github.com/chrom-ar/vora-cli/internal/render"
	"github.com/spf13/cobra"
)

func newLoginCmd(a *app) *cobra.Command {
	var noBrowser, agent bool
	c := &cobra.Command{
		Use:   "login",
		Short: "Sign in through the browser",
		Long: "Sign in by approving a code in the browser, on this machine or any other\n" +
			"(over SSH, in a container). The token is kept in the keychain, or in a\n" +
			"file only you can read where there's none.",
		Example: "  vora login\n" +
			"  vora login --url http://localhost:4000 --no-browser\n" +
			"  vora login --agent",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			s, err := a.resolve()
			if err != nil {
				return err
			}
			anon, err := api.New(api.Options{
				URL: s.url, Lang: s.lang, UserAgent: a.userAgent(), HTTPClient: a.env.HTTPClient,
				Logger: a.logger, NoRetry: true,
			})
			if err != nil {
				return usageError{err}
			}
			open := a.env.StdoutIsTerminal && !noBrowser
			grant, err := auth.Login(ctx, anon, a.clientName(), agent,
				func(d *api.DeviceCode) { a.showCode(d, s.url, open) }, a.env.Sleep)
			if err != nil {
				return err
			}

			c, err := a.newClient(s.url, grant.Token, s.lang)
			if err != nil {
				return err
			}
			cfg, store, err := a.config()
			if err != nil {
				return err
			}
			previous, _ := store.Get(s.url)
			me, _, err := c.Me(ctx)
			if err == nil {
				err = store.Set(s.url, grant.Token)
			}
			if err == nil {
				cfg.URL = s.url
				err = cfg.Save(a.configPath())
			}
			if err != nil {
				// Not stored: the new token mustn't stay valid on the server either.
				rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
				_ = c.RevokeToken(rctx)
				cancel()
				return err
			}
			if previous != "" && previous != grant.Token {
				// Best effort: the old token is no longer kept here, so it
				// shouldn't stay valid either.
				if old, err := a.newClient(s.url, previous, s.lang); err == nil {
					_ = old.RevokeToken(ctx)
				}
			}
			a.out("Signed in to %s as %s (token %q, %s).", s.url, render.Safe(cmp.Or(me.User.Email, grant.User.Email)),
				render.Safe(me.Token.Name), render.Safe(accessText(me.Token)))
			if s.fromEnv {
				a.warn("VORA_TOKEN is set, and it wins over the token just stored")
			}
			a.nextSteps(me)
			return nil
		},
	}
	c.Flags().BoolVar(&noBrowser, "no-browser", false, "print the URL without opening a browser")
	c.Flags().BoolVar(&agent, "agent", false, "ask for a token marked as an agent's: the approval page starts with that toggle on; you decide")
	return c
}

// showCode tells the person what to approve. The device code itself is a
// secret and is never printed. Only a page on the Vora being signed
// in to is opened.
func (a *app) showCode(d *api.DeviceCode, origin string, open bool) {
	w := a.env.Stderr
	fmt.Fprintf(w, "First copy your one-time code: %s\n", render.Safe(d.UserCode))
	uri := render.Safe(d.VerificationURI)
	switch {
	case open && d.VerificationURIComplete != "" && sameOrigin(d.VerificationURIComplete, origin):
		fmt.Fprintf(w, "Then open %s (opening it for you…)\n", render.Safe(d.VerificationURIComplete))
		_ = a.env.OpenBrowser(d.VerificationURIComplete)
	default:
		fmt.Fprintf(w, "Then open %s and enter it.\n", uri)
	}
	fmt.Fprintln(w, "Waiting for you to approve…")
}

func sameOrigin(raw, origin string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	o, err := api.OriginOf(u.Scheme + "://" + u.Host)
	return err == nil && o == origin
}

// accessText is "write access" or "read-only access", then ", for an
// agent", then ", only <org>".
func accessText(t api.TokenInfo) string {
	text := "write access"
	if t.Access == "read" {
		text = "read-only access"
	}
	if t.Agent {
		text += ", for an agent"
	}
	if t.Organization != "" {
		text += ", only " + t.Organization
	}
	return text
}

// defaultText is acme, or acme/api.
func defaultText(d auth.Default) string {
	if d.Workspace == "" {
		return d.Org
	}
	return d.Org + "/" + d.Workspace
}

func newLogoutCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "logout",
		Short:   "Revoke this machine's token and forget it",
		Example: "  vora logout\n  vora logout --url http://localhost:4000",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.resolve()
			if err != nil {
				return err
			}
			if s.fromEnv {
				return usageError{errors.New("VORA_TOKEN is set: unset it to sign out (revoke the token in Vora's settings, under Personal tokens)")}
			}
			if s.token == "" {
				a.out("Not signed in to %s.", s.url)
				return nil
			}
			c, err := a.newClient(s.url, s.token, s.lang)
			if err != nil {
				return err
			}
			if err := c.RevokeToken(cmd.Context()); err != nil && !errors.Is(err, api.ErrUnauthorized) {
				a.warn("couldn't revoke the token on %s (%s); it may still be valid: revoke it in Vora's settings, under Personal tokens.",
					s.url, render.Safe(err.Error()))
			}
			if err := a.store.Delete(s.url); err != nil {
				return err
			}
			a.out("Signed out of %s.", s.url)
			return nil
		},
	}
}

func newWhoamiCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "whoami",
		Short:   "Who the token is, its access, organizations",
		Example: "  vora whoami\n  vora whoami --json",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, s, err := a.client()
			if err != nil {
				return err
			}
			me, raw, err := c.Me(cmd.Context())
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			name := ""
			if n := me.User.FullName(); n != "" {
				name = " (" + n + ")"
			}
			a.out("%s", render.Safe(fmt.Sprintf("%s%s on %s", me.User.Email, name, s.url)))
			from := ""
			if s.fromEnv {
				from = " from VORA_TOKEN"
			}
			a.out("%s", render.Safe(fmt.Sprintf("Token \"%s\"%s: %s", me.Token.Name, from, accessText(me.Token))))
			if d, ok := a.defaultFor(s.url); ok {
				a.out("Default: %s", render.Safe(defaultText(d)))
			}
			if len(me.Organizations) > 0 {
				rows := make([][]string, 0, len(me.Organizations))
				for _, o := range me.Organizations {
					rows = append(rows, []string{o.Slug, o.Name, o.Role})
				}
				a.out("\n%s", render.Table([]string{"ORGANIZATION", "NAME", "ROLE"}, rows))
			}
			return nil
		},
	}
}

// nextSteps tells someone who just signed in where to go from here.
func (a *app) nextSteps(me *api.Me) {
	switch orgs := me.Organizations; len(orgs) {
	case 0:
		a.progress("You aren't in any organization yet: ask for an invitation.")
	case 1:
		a.progress("You're in %s (%s). Next: vora workspaces list", render.Safe(orgs[0].Name), render.Safe(orgs[0].Role))
	default:
		a.progress("You're in %d organizations. Pick one: vora use <org>/<workspace>", len(orgs))
	}
}

// clientName is what Vora's approval page shows: vora <version> on
// <host>, at most 100 characters.
func (a *app) clientName() string {
	host, err := a.env.Hostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	name := fmt.Sprintf("vora %s on %s", a.env.Build.Version, host)
	return name[:min(len(name), 100)]
}

// revokeTimeout bounds revoking a token vora couldn't keep, after Ctrl-C.
const revokeTimeout = 5 * time.Second
