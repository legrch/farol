package edit

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// probe records every port call of one edit or observation in order.
type probe struct {
	calls []string

	early, refusal             ledger.Refusal
	renew, admit, bound, check error
	open, execute, observe     error
	answer                     *repo.SettingsAnswer
	record                     repo.SettingsRecord
	read, observer             error

	outcomes []ledger.Outcome
	retained []repo.SettingsObserver
	settled  []ledger.Edit
}

var errInvalid, errBusy = errors.New("invalid"), errors.New("busy")

func (p *probe) call(name string) { p.calls = append(p.calls, name) }

func (p *probe) service() *Service {
	return New(Dependencies{Ledger: p, Renew: func(context.Context) error { p.call("renew"); return p.renew },
		Observer: func(string, uint64) (repo.SettingsObserver, error) {
			p.call("reader")
			if p.observer != nil {
				return nil, p.observer
			}
			return retained{p}, nil
		},
		Invalid: func() error { return errInvalid }, InProgress: func() error { return errBusy }})
}

func (p *probe) CheckEdit(context.Context) (ledger.Refusal, error) {
	p.call("check")
	return p.early, nil
}
func (p *probe) AdmitEdit(_ context.Context, operation string, edit ledger.Edit) (ledger.Refusal, repo.SettingsAdmission, error) {
	p.call("admit " + operation + " " + edit.Workspace + " " + edit.Path)
	if p.admit != nil || p.refusal != ledger.Admitted {
		return p.refusal, nil, p.admit
	}
	return ledger.Admitted, p, nil
}
func (p *probe) Finish(_ context.Context, outcome ledger.Outcome, observer repo.SettingsObserver) {
	p.call("finish")
	p.outcomes, p.retained = append(p.outcomes, outcome), append(p.retained, observer)
}
func (p *probe) ReadEdit(context.Context, string, ledger.Edit) (repo.SettingsRecord, error) {
	p.call("read")
	return p.record, p.read
}
func (p *probe) SettleEdit(_ context.Context, _ string, edit ledger.Edit) error {
	p.call("settle")
	p.settled = append(p.settled, edit)
	return nil
}
func (p *probe) Bound() (uint64, error) { p.call("bound"); return 3, p.bound }
func (p *probe) Validate() error        { p.call("validate"); return p.check }
func (p *probe) Open(_ context.Context, generation uint64) (capability.SettingsExecution, error) {
	p.call("open")
	if p.open != nil || generation != 3 {
		return nil, p.open
	}
	return execution{p}, nil
}

type execution struct{ p *probe }

func (e execution) Execute(context.Context) (*repo.SettingsAnswer, error) {
	e.p.call("execute")
	if e.p.execute != nil {
		return nil, e.p.execute
	}
	return e.p.answer, nil
}
func (e execution) Observer() repo.SettingsObserver { return retained(e) }

// retained is what the record may keep: never the execution itself.
type retained struct{ p *probe }

func (e retained) Observe(context.Context, repo.SettingsObservation) (*repo.SettingsAnswer, error) {
	e.p.call("observe")
	if e.p.observe != nil {
		return nil, e.p.observe
	}
	return e.p.answer, nil
}

func command(p *probe) EditCommand {
	return EditCommand{OperationID: "op", Workspace: "work", Path: "note.md", Request: p}
}

func TestEditSettlesOnlyADurableTerminal(t *testing.T) {
	for _, test := range []struct {
		phase, publication string
		settled            bool
	}{
		{"completed", "durable", true},
		{"failed", "durable", true},
		{"outcome_unknown", "durable", false},
		{"completed", "memory_only", false},
		{"failed", "memory_only", false},
	} {
		p := &probe{answer: &repo.SettingsAnswer{Phase: test.phase, Publication: test.publication}}
		if _, err := p.service().Edit(context.Background(), command(p)); err != nil {
			t.Fatal(err)
		}
		if len(p.outcomes) != 1 || p.outcomes[0].Settled != test.settled {
			t.Fatal(test.phase, test.publication, p.outcomes)
		}
	}
}
