package edit

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestEditRunsEveryStepInOrderAndStopsAtTheFirstRefusal(t *testing.T) {
	cause := errors.New("cause")
	all := []string{"check", "renew", "bound", "admit op work note.md", "validate", "open", "execute", "finish"}
	for _, test := range []struct {
		name     string
		fail     func(*probe)
		calls    []string
		consumed bool
		settled  []bool
	}{
		{"complete", func(*probe) {}, all, false, []bool{true}},
		{"early refusal", func(p *probe) { p.early = ledger.Reserved }, all[:1], true, nil},
		{"renewal", func(p *probe) { p.renew = cause }, all[:2], false, nil},
		{"bounds", func(p *probe) { p.bound = cause }, all[:3], false, nil},
		{"claim", func(p *probe) { p.admit = cause }, all[:4], false, nil},
		{"admission", func(p *probe) { p.refusal = ledger.Frozen }, all[:4], true, nil},
		{"validation", func(p *probe) { p.check = cause }, append(slices.Clone(all[:5]), "finish"), false, []bool{true}},
		{"authority", func(p *probe) { p.open = cause }, append(slices.Clone(all[:6]), "finish"), false, []bool{true}},
		{"execution", func(p *probe) { p.execute = cause }, all, false, []bool{false}},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := &probe{answer: &repo.SettingsAnswer{Phase: "completed", Publication: "durable", Response: "response"}}
			test.fail(p)
			out, err := p.service().Edit(context.Background(), command(p))
			if !slices.Equal(p.calls, test.calls) {
				t.Fatal("order", p.calls)
			}
			switch {
			case test.name == "complete":
				if err != nil || out.Response != "response" {
					t.Fatal(out, err)
				}
			case test.consumed:
				if out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed" {
					t.Fatal("not consumed", out, err)
				}
			default:
				if out != nil || err != cause {
					t.Fatal("cause lost", out, err)
				}
			}
			var got []bool
			for _, o := range p.outcomes {
				got = append(got, o.Settled)
			}
			if !slices.Equal(got, test.settled) {
				t.Fatal("settlement", got)
			}
			// Only a started execution is retained.
			if len(p.retained) == 1 && (p.retained[0] != nil) != slices.Contains(p.calls, "execute") {
				t.Fatal("retained observer", p.retained)
			}
			if len(p.retained) == 1 && p.retained[0] != nil && p.retained[0] != repo.SettingsObserver(retained{p}) {
				t.Fatal("the record keeps the execution, with the edit", p.retained)
			}
		})
	}
}
