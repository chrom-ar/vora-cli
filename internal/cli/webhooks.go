package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
	"github.com/chrom-ar/vora-cli/internal/target"
)

func newWebhooksCmd(a *app) *cobra.Command {
	return group("webhooks", "Where Vora POSTs the workspace's events: scans and prover results",
		"  vora webhooks list\n  vora webhooks create 'Triage agent' https://agent.example.com/vora --events scan.finished",
		newWebhooksListCmd(a), newWebhooksEventsCmd(a), newWebhooksShowCmd(a), newWebhooksDeliveriesCmd(a),
		newWebhooksCreateCmd(a), newWebhooksEditCmd(a), newWebhooksRotateCmd(a), newWebhooksTestCmd(a),
		newWebhooksDeleteCmd(a), newWebhooksRedeliverCmd(a))
}

// webhookID is the full id ref names: a full id as is, or a prefix of 8
// or more characters looked up in the workspace's webhooks.
func (a *app) webhookID(ctx context.Context, tr *api.Tenant, ref string) (string, error) {
	return fullID(ref, "webhook", "run vora webhooks list", func(prefix string) ([]string, error) {
		page, err := tr.Webhooks(ctx)
		if err != nil {
			return nil, err
		}
		var found []string
		for _, w := range page.Items {
			if strings.HasPrefix(w.ID, prefix) {
				found = append(found, w.ID)
			}
		}
		return found, nil
	})
}

// deliveryID is the full id ref names among a webhook's deliveries,
// read page by page until a page has it.
func (a *app) deliveryID(ctx context.Context, tr *api.Tenant, webhookID, ref string) (string, error) {
	return fullID(ref, "delivery", "run vora webhooks deliveries "+shortID(webhookID), func(prefix string) ([]string, error) {
		q := api.Query{"limit": {"100"}}
		for {
			page, err := tr.Deliveries(ctx, webhookID, q, false)
			if err != nil {
				return nil, err
			}
			var found []string
			for _, d := range page.Items {
				if strings.HasPrefix(d.ID, prefix) {
					found = append(found, d.ID)
				}
			}
			if len(found) > 0 || page.NextCursor == "" {
				return found, nil
			}
			q["cursor"] = []string{page.NextCursor}
		}
	})
}

// fullID resolves ref: a full id as is, or a prefix find matches. One
// match is the id; several are ambiguous, as Vora says of scans; none is
// an error saying where to look.
func fullID(ref, what, look string, find func(prefix string) ([]string, error)) (string, error) {
	id := strings.ToLower(ref)
	if target.IsFullID(id) {
		return id, nil
	}
	if !ruleIDRe.MatchString(id) {
		return "", usageError{fmt.Errorf("%q isn't a %s: give its id or its first 8 or more characters", ref, what)}
	}
	found, err := find(id)
	switch {
	case err != nil:
		return "", err
	case len(found) == 1:
		return found[0], nil
	case len(found) == 0:
		return "", fmt.Errorf("no %s %s in this workspace: %s", what, render.Safe(ref), look)
	}
	return "", &api.Error{Status: http.StatusBadRequest, Code: "ambiguous", Matches: found,
		Message: fmt.Sprintf("%s is the start of more than one %s. Give more characters.", render.Safe(ref), what)}
}

func newWebhooksListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "The workspace's webhooks",
		Example: "  vora webhooks list\n  vora webhooks list --json",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			a.forbidden = "read webhooks"
			page, err := tr.Webhooks(cmd.Context())
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(page.JSON(false))
			}
			if len(page.Items) == 0 {
				a.out("No webhooks yet: vora webhooks create")
				return nil
			}
			rows := make([][]string, 0, len(page.Items))
			for _, w := range page.Items {
				rows = append(rows, []string{shortID(w.ID), w.Name, w.URL, strings.Join(w.Events, ","), render.Ago(w.CreatedAt, a.env.Now())})
			}
			a.out("%s", trimTable(render.Table([]string{"WEBHOOK", "NAME", "URL", "EVENTS", "CREATED"}, rows)))
			return nil
		},
	}
}

func newWebhooksEventsCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "events",
		Short:   "The events a webhook can subscribe to",
		Example: "  vora webhooks events",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			a.forbidden = "read webhooks"
			events, raw, err := tr.WebhookEvents(cmd.Context())
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			rows := make([][]string, 0, len(events))
			for _, e := range events {
				rows = append(rows, []string{e.Name, e.Label})
			}
			a.out("%s", trimTable(render.Table([]string{"EVENT", "LABEL"}, rows)))
			return nil
		},
	}
}

func newWebhooksShowCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "show <id>",
		Short:   "One webhook: where it POSTs and which events",
		Example: "  vora webhooks show 7f0b1c2d",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read webhooks"
			id, err := a.webhookID(ctx, tr, args[0])
			if err != nil {
				return err
			}
			w, raw, err := tr.Webhook(ctx, id)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.out("Webhook %s: %s", shortID(w.ID), render.Safe(w.Name))
			a.fields([][2]string{{"URL", w.URL}, {"Events", strings.Join(w.Events, ", ")},
				{"Created", a.stamp(w.CreatedAt)}, {"Id", w.ID}})
			return nil
		},
	}
}

func newWebhooksDeliveriesCmd(a *app) *cobra.Command {
	var l listFlags
	c := &cobra.Command{
		Use:     "deliveries <id>",
		Short:   "A webhook's deliveries, newest first",
		Example: "  vora webhooks deliveries 7f0b1c2d\n  vora webhooks deliveries 7f0b1c2d --all --json",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			tr, err := a.inWorkspace(ctx)
			if err != nil {
				return err
			}
			a.forbidden = "read webhooks"
			id, err := a.webhookID(ctx, tr, args[0])
			if err != nil {
				return err
			}
			return printList(ctx, a, tr, "/webhooks/"+api.Seg(id)+"/deliveries", nil, &l, a.deliveryTable, "No deliveries yet.")
		},
	}
	l.add(c)
	return c
}

func (a *app) deliveryTable(ds []api.Delivery) string {
	rows := make([][]string, 0, len(ds))
	for _, d := range ds {
		status, code, latency := d.Status, "-", "-"
		if d.RedeliveryOfID != "" {
			status += " (again)"
		}
		if d.ResponseCode != nil {
			code = strconv.Itoa(*d.ResponseCode)
		}
		if d.LatencyMS != nil {
			latency = strconv.Itoa(*d.LatencyMS) + "ms"
		}
		rows = append(rows, []string{shortID(d.ID), d.Event, status, code, latency, render.Ago(d.InsertedAt, a.env.Now()), firstLine(d.Error, 60)})
	}
	return trimTable(render.Table([]string{"DELIVERY", "EVENT", "STATUS", "CODE", "LATENCY", "WHEN", "ERROR"}, rows))
}

// firstLine is s's first line, cut to n characters.
func firstLine(s string, n int) string {
	s, _, _ = strings.Cut(s, "\n")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// eventList is --events: a comma list, trimmed, empty items left out.
func eventList(s string) []string {
	var events []string
	for e := range strings.SplitSeq(s, ",") {
		if e = strings.TrimSpace(e); e != "" {
			events = append(events, e)
		}
	}
	return events
}

// tellSecret prints a webhook's secret once, and says it won't be again.
func (a *app) tellSecret(secret string) {
	a.out("%-12s %s", "Secret", render.Safe(secret))
	fmt.Fprintln(a.env.Stderr, "Keep it now: Vora won't show it again (vora webhooks rotate makes a new one).")
}

func newWebhooksCreateCmd(a *app) *cobra.Command {
	var events string
	c := &cobra.Command{
		Use:   "create <name> <url>",
		Short: "Add a webhook; its signing secret is shown once",
		Example: "  vora webhooks create 'Triage agent' https://agent.example.com/vora --events scan.finished,scan.failed\n" +
			"  vora webhooks events   # what --events takes",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 2 {
				return usageError{errors.New("create needs a name and an https:// address")}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			list := eventList(events)
			if len(list) == 0 {
				return usageError{errors.New("create needs --events: a comma list, see vora webhooks events")}
			}
			tr, err := a.inWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			a.forbidden = "create webhooks"
			w, raw, err := tr.CreateWebhook(cmd.Context(), args[0], args[1], list)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.out("Webhook %s created: %s → %s", shortID(w.ID), render.Safe(w.Name), render.Safe(w.URL))
			a.tellSecret(w.Secret)
			return nil
		},
	}
	c.Flags().StringVar(&events, "events", "", "the events to POST, a comma list (vora webhooks events)")
	return c
}

func newWebhooksEditCmd(a *app) *cobra.Command {
	var name, url, events string
	c := &cobra.Command{
		Use:     "edit <id>",
		Short:   "Change a webhook's name, address or events; its secret stays",
		Example: "  vora webhooks edit 7f0b1c2d --events scan.finished,scan.failed,scan.skipped",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if cmd.Flags().Changed("name") {
				body["name"] = name
			}
			if cmd.Flags().Changed("url") {
				body["url"] = url
			}
			if cmd.Flags().Changed("events") {
				body["events"] = eventList(events)
			}
			if len(body) == 0 {
				return usageError{errors.New("edit needs at least one of --name, --url, --events")}
			}
			return a.webhookWrite(cmd, args[0], "change webhooks", func(ctx context.Context, tr *api.Tenant, id string) error {
				w, raw, err := tr.UpdateWebhook(ctx, id, body)
				if err != nil {
					return err
				}
				if a.flags.json {
					return a.printJSON(raw)
				}
				a.out("Webhook %s changed.", shortID(w.ID))
				return nil
			})
		},
	}
	c.Flags().StringVar(&name, "name", "", "its name")
	c.Flags().StringVar(&url, "url", "", "where to POST, https://")
	c.Flags().StringVar(&events, "events", "", "the events to POST, a comma list; replaces the ones it had")
	return c
}

func newWebhooksRotateCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "rotate <id>",
		Short:   "Give a webhook a new signing secret; the old one stops at once",
		Example: "  vora webhooks rotate 7f0b1c2d",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.webhookWrite(cmd, args[0], "change webhooks", func(ctx context.Context, tr *api.Tenant, id string) error {
				w, raw, err := tr.RotateWebhook(ctx, id)
				if err != nil {
					return err
				}
				if a.flags.json {
					return a.printJSON(raw)
				}
				a.out("Webhook %s has a new secret; the old one stopped signing.", shortID(w.ID))
				a.tellSecret(w.Secret)
				return nil
			})
		},
	}
}

func newWebhooksTestCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "test <id>",
		Short:   "Send webhook.test; exit 0 only when the receiver answered 2xx",
		Example: "  vora webhooks test 7f0b1c2d",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.webhookWrite(cmd, args[0], "change webhooks", func(ctx context.Context, tr *api.Tenant, id string) error {
				res, err := tr.TestWebhook(ctx, id)
				if err != nil {
					return err
				}
				if a.flags.json {
					if err := a.printJSON(res.Raw); err != nil {
						return err
					}
					if !res.Delivered {
						return verdictError{code: "not_delivered", message: "not delivered", told: true}
					}
					return nil
				}
				a.forbidden = "read webhooks"
				w, _, err := tr.Webhook(ctx, id)
				if err != nil {
					return err
				}
				var line string
				switch {
				case res.Delivered:
					line = fmt.Sprintf("Delivered to %s (%d).", render.Safe(w.URL), deref0(res.Status))
				case res.Status != nil:
					line = fmt.Sprintf("Not delivered: %s answered %d.", render.Safe(w.URL), *res.Status)
				default:
					line = fmt.Sprintf("Not delivered: %s couldn't be reached (timeout, DNS or TLS).", render.Safe(w.URL))
				}
				a.out("%s", line)
				if !res.Delivered {
					return verdictError{code: "not_delivered", message: line, told: true}
				}
				return nil
			})
		},
	}
}

func deref0(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

func newWebhooksDeleteCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "delete <id>",
		Short:   "Delete a webhook; asks first unless --yes",
		Example: "  vora webhooks delete 7f0b1c2d\n  vora webhooks delete 7f0b1c2d --yes",
		Args:    oneArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.flags.yes && !a.env.StdinIsTerminal {
				return usageError{errors.New("delete needs --yes when it can't ask")}
			}
			return a.webhookWrite(cmd, args[0], "delete webhooks", func(ctx context.Context, tr *api.Tenant, id string) error {
				if !a.flags.yes {
					a.forbidden = "read webhooks"
					w, _, err := tr.Webhook(ctx, id)
					if err != nil {
						return err
					}
					if !confirm(a.env.Stdin, a.env.Stderr, fmt.Sprintf("Delete webhook %s (%s)?", shortID(w.ID), render.Safe(w.Name))) {
						fmt.Fprintln(a.env.Stderr, "Not deleted.")
						return nil
					}
					a.forbidden = "delete webhooks"
				}
				if err := tr.DeleteWebhook(ctx, id); err != nil {
					return err
				}
				if a.flags.json {
					return nil
				}
				a.out("Webhook %s deleted.", shortID(id))
				return nil
			})
		},
	}
}

func newWebhooksRedeliverCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "redeliver <id> <delivery>",
		Short:   "Send one delivery again, freshly signed",
		Example: "  vora webhooks deliveries 7f0b1c2d\n  vora webhooks redeliver 7f0b1c2d 9a8b7c6d",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 2 {
				return usageError{errors.New("redeliver needs a webhook and one of its deliveries")}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.webhookWrite(cmd, args[0], "change webhooks", func(ctx context.Context, tr *api.Tenant, id string) error {
				a.forbidden = "read webhooks"
				delivery, err := a.deliveryID(ctx, tr, id, args[1])
				if err != nil {
					return err
				}
				a.forbidden = "change webhooks"
				raw, err := tr.Redeliver(ctx, id, delivery)
				if err != nil {
					return err
				}
				if a.flags.json {
					return a.printAnswer(raw)
				}
				a.out("Delivery %s sent again.", shortID(delivery))
				return nil
			})
		},
	}
}

// webhookWrite is what the webhook writes share: the workspace, the full
// id (a prefix looked up, with the read hint), then the call with the
// write's hint.
func (a *app) webhookWrite(cmd *cobra.Command, ref, forbidden string, call func(ctx context.Context, tr *api.Tenant, id string) error) error {
	ctx := cmd.Context()
	tr, err := a.inWorkspace(ctx)
	if err != nil {
		return err
	}
	a.forbidden = "read webhooks"
	id, err := a.webhookID(ctx, tr, ref)
	if err != nil {
		return err
	}
	a.forbidden = forbidden
	return call(ctx, tr, id)
}

// confirm asks question on out and reads the answer from in: only y or
// yes, in any case, is a yes.
func confirm(in io.Reader, out io.Writer, question string) bool {
	fmt.Fprint(out, question+" [y/N] ")
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// printAnswer is --json for a route that may answer nothing: Vora's JSON
// as is, and nothing for an empty answer.
func (a *app) printAnswer(raw []byte) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	return a.printJSON(raw)
}
