package cli

import (
	"encoding/json"
	"testing"

	"github.com/chrom-ar/vora-cli/internal/api"
)

// An id wins over a name that looks like it; names match in any case,
// spaces and all.
func TestMatchProfile(t *testing.T) {
	ps := []api.Profile{
		{ID: "PrfOther7Kq2X", Name: "PrfDevOps7Kq2"},
		{ID: "PrfDevOps7Kq2", Name: "DevOps"},
		{ID: "PrfPlat7Kq2XY", Name: "Platform team"},
	}
	for ref, want := range map[string]string{
		"PrfDevOps7Kq2": "PrfDevOps7Kq2",
		"devops":        "PrfDevOps7Kq2",
		"platform TEAM": "PrfPlat7Kq2XY",
		"Nope":          "",
	} {
		got := ""
		if p := matchProfile(ps, ref); p != nil {
			got = p.ID
		}
		if got != want {
			t.Errorf("matchProfile(%q) = %q, want %q", ref, got, want)
		}
	}
}

func TestMembersAfter(t *testing.T) {
	ana, luis := "ana@acme.example", "luis@acme.example"
	current := []api.Member{
		{UserID: "UsrAnax7Kq2X", Email: ana, Lead: true},
		{UserID: "UsrLuis7Kq2X", Email: luis},
	}
	type c struct {
		add, lead, remove []string
		set               bool
		want              string
	}
	for name, tc := range map[string]c{
		"add someone new":         {add: []string{"rita@acme.example"}, want: `[{"lead":true,"user_id":"UsrAnax7Kq2X"},{"user_id":"UsrLuis7Kq2X"},{"email":"rita@acme.example"}]`},
		"add someone there":       {add: []string{"LUIS@acme.example"}, want: `[{"lead":true,"user_id":"UsrAnax7Kq2X"},{"user_id":"UsrLuis7Kq2X"}]`},
		"add a lead keeps a lead": {add: []string{ana}, want: `[{"lead":true,"user_id":"UsrAnax7Kq2X"},{"user_id":"UsrLuis7Kq2X"}]`},
		"lead someone there":      {lead: []string{luis}, want: `[{"lead":true,"user_id":"UsrAnax7Kq2X"},{"lead":true,"user_id":"UsrLuis7Kq2X"}]`},
		"remove in another case":  {remove: []string{"ANA@ACME.EXAMPLE"}, lead: []string{luis}, want: `[{"lead":true,"user_id":"UsrLuis7Kq2X"}]`},
		"set":                     {set: true, lead: []string{ana}, add: []string{luis}, want: `[{"email":"ana@acme.example","lead":true},{"email":"luis@acme.example"}]`},
		"remove someone absent":   {remove: []string{"rita@acme.example"}, want: "error: rita@acme.example isn't on this profile"},
		"add and remove":          {add: []string{luis}, remove: []string{luis}, want: "error: luis@acme.example is both added and removed"},
		"set and remove":          {set: true, remove: []string{luis}, add: []string{ana}, want: "error: --set takes --add and --lead only"},
	} {
		got, err := membersAfter(current, tc.add, tc.lead, tc.remove, tc.set)
		s := ""
		if err != nil {
			s = "error: " + err.Error()
		} else {
			b, _ := json.Marshal(got)
			s = string(b)
		}
		if s != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", name, s, tc.want)
		}
	}
}
