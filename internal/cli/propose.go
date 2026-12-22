package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

// proposalFlags are what goes with a proposed decision.
type proposalFlags struct {
	reason, code, condition, evidence, evidenceFile string
}

func newFindingsProposeCmd(a *app) *cobra.Command {
	var f proposalFlags
	c := &cobra.Command{
		Use:   "propose <id|url> dismiss|accept|conditional|reopen",
		Short: "Ask a person to decide a finding; nothing changes until they do",
		Long: "Files a decision for a person to make, with the reason and the evidence for\n" +
			"it: the way for an agent to have its say. It needs only leave to read\n" +
			"findings, and a token that can write. It replaces your own proposal still\n" +
			"waiting on the finding.",
		Example: "  vora findings propose 3f1c9a52 dismiss --reason-code false_positive \\\n" +
			"    --reason 'The value is a bound parameter' --evidence-file evidence.txt\n" +
			"  vora findings propose 3f1c9a52 conditional --reason 'Internal tool' --condition 'Only behind the VPN'",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 2 {
				return usageError{errors.New("propose takes a finding and a decision: dismiss, accept, conditional or reopen")}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			decision := args[1]
			if err := f.check(decision); err != nil {
				return err
			}
			body := map[string]any{"decision": decision}
			evidence := f.evidence
			if f.evidenceFile != "" {
				var err error
				if evidence, err = a.readText(f.evidenceFile); err != nil {
					return err
				}
			}
			if strings.TrimSpace(evidence) == "" && (cmd.Flags().Changed("evidence") || cmd.Flags().Changed("evidence-file")) {
				return usageError{errors.New("the evidence is empty")}
			}
			for key, v := range map[string]string{"reason": f.reason, "reason_code": f.code, "condition": f.condition, "evidence": evidence} {
				if v != "" {
					body[key] = v
				}
			}
			return a.propose(cmd, args[0], body)
		},
	}
	c.Flags().StringVar(&f.reason, "reason", "", "why, in a few words; every decision but reopen needs it")
	c.Flags().StringVar(&f.code, "reason-code", "", "with dismiss: false_positive, not_exploitable, accepted_risk, fixed_elsewhere or duplicate")
	c.Flags().StringVar(&f.condition, "condition", "", "with conditional: what must keep holding")
	c.Flags().StringVar(&f.evidence, "evidence", "", "what shows it, as plain text up to 8,000 characters")
	c.Flags().StringVar(&f.evidenceFile, "evidence-file", "", "the evidence from a file; - reads stdin")
	return c
}

func (f *proposalFlags) check(decision string) error {
	if err := cmp.Or(
		oneOf("decision", cmp.Or(decision, " "), "dismiss", "accept", "conditional", "reopen"),
		oneOf("reason code", f.code, slices.DeleteFunc(slices.Clone(reasonCodes), func(c string) bool { return c == "rule" })...),
	); err != nil {
		return err
	}
	switch {
	case f.reason == "" && decision != "reopen":
		return usageError{fmt.Errorf("%s needs --reason", decision)}
	case f.code == "" && decision == "dismiss":
		return usageError{errors.New("dismiss needs --reason-code")}
	case f.code != "" && decision != "dismiss":
		return usageError{errors.New("--reason-code goes with dismiss")}
	case f.condition == "" && decision == "conditional":
		return usageError{errors.New("conditional needs --condition")}
	case f.condition != "" && decision != "conditional":
		return usageError{errors.New("--condition goes with conditional")}
	case f.evidence != "" && f.evidenceFile != "":
		return usageError{errors.New("give one of --evidence and --evidence-file")}
	}
	return nil
}

func (a *app) propose(cmd *cobra.Command, ref string, body map[string]any) error {
	return a.onFinding(cmd, ref, "read findings", func(ctx context.Context, tr *api.Tenant, id string) error {
		f, raw, err := tr.Propose(ctx, id, body)
		if err != nil {
			return err
		}
		if a.flags.json {
			return a.printJSON(raw)
		}
		what := body["decision"].(string)
		if code, ok := body["reason_code"].(string); ok {
			what += " (" + code + ")"
		}
		a.out("Proposed for %s: %s. A person decides: %s", shortID(f.ID), what, render.Safe(f.WebURL))
		return nil
	})
}
