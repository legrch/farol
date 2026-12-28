package edit

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestExecuteRunsEveryStepInOrderAndStopsAtTheFirstRefusal(t *testing.T) {
	cause := errors.New("cause")
	all := []string{"check", "renew", "bound", "admit op work note.md", "open", "execute", "finish"}
	for _, test := range []struct {
		name    string
		fail    func(*probe, *capability.EditInput)
		calls   []string
		said    string
		settled []bool
	}{
		{"complete", func(*probe, *capability.EditInput) {}, all, "", []bool{true}},
		{"early refusal", func(p *probe, _ *capability.EditInput) { p.early = ledger.Reserved }, all[:1], usedCode, nil},
		{"renewal", func(p *probe, _ *capability.EditInput) { p.renew = cause }, all[:2], "cause", nil},
		{"bounds", func(p *probe, _ *capability.EditInput) { p.size = 1 << 20 }, all[:3], invalidCode, nil},
		{"claim", func(p *probe, _ *capability.EditInput) { p.admit = cause }, all[:4], "cause", nil},
		{"admission", func(p *probe, _ *capability.EditInput) { p.refusal = ledger.Frozen }, all[:4], usedCode, nil},
		{"validation", func(_ *probe, in *capability.EditInput) { in.Operation.Edits[0].NewText = "old" },
			append(slices.Clone(all[:4]), "finish"), invalidCode, []bool{true}},
		{"authority", func(p *probe, _ *capability.EditInput) { p.open = cause }, append(slices.Clone(all[:5]), "finish"), "cause", []bool{true}},
		{"execution", func(p *probe, _ *capability.EditInput) { p.execute = cause }, all, "cause", []bool{false}},
		// The effect may have happened: an answer to another question settles
		// nothing.
		{"crossed answer", func(p *probe, _ *capability.EditInput) { p.answer.OperationID = "other" }, all, crossedCode, []bool{false}},
		{"no answer", func(p *probe, _ *capability.EditInput) { p.answer = nil }, all, crossedCode, []bool{false}},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, in := &probe{answer: completed("durable")}, input()
			test.fail(p, &in)
			out, err := p.service().Execute(context.Background(), selected, in)
			if !slices.Equal(p.calls, test.calls) {
				t.Fatal("order", p.calls)
			}
			if said(err) != test.said || (out != nil) != (err == nil) || err == nil && (out != p.answer || !reflect.DeepEqual(p.edited, in.Operation) || p.under != in.Authority) {
				t.Fatal(out, err)
			}
			var got []bool
			for _, o := range p.outcomes {
				got = append(got, o.Settled)
				if o.Failure != err {
					t.Fatal("the record keeps another failure", o.Failure)
				}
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

func TestExecuteSettlesOnlyADurableTerminal(t *testing.T) {
	const unknown = "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"
	for _, test := range []struct {
		answer  *mutation.Outcome
		settled bool
	}{
		{completed("durable"), true},
		{ended("failed", "WORKSPACE_NOT_FOUND", "durable"), true},
		{ended("outcome_unknown", unknown, "durable"), false},
		{completed("memory_only"), false},
		{ended("failed", "WORKSPACE_NOT_FOUND", "memory_only"), false},
	} {
		p := &probe{answer: test.answer}
		if out, err := p.service().Execute(context.Background(), selected, input()); err != nil || out != test.answer {
			t.Fatal(out, err)
		}
		if len(p.outcomes) != 1 || p.outcomes[0].Settled != test.settled {
			t.Fatal(test.answer.Phase, test.answer.Publication, p.outcomes)
		}
	}
}
