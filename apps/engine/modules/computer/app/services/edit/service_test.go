package edit

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// probe records every port call of one edit or observation in order.
type probe struct {
	calls []string

	early, refusal         ledger.Refusal
	renew, admit, bound    error
	open, execute, observe error
	answer                 *mutation.Outcome
	record                 repo.SettingsRecord
	read, observer         error
	size                   int

	edited   mutation.Edit
	under    connector.Publication
	outcomes []ledger.Outcome
	retained []repo.SettingsObserver
	settled  []ledger.Edit
}

const (
	invalidCode = "COMPUTER_INVALID_REQUEST (contract)"
	busyCode    = "COMPUTER_MUTATION_IN_PROGRESS (operation-store)"
	usedCode    = "settings_mutation_attempt_consumed"
	crossedCode = "settings_mutation_result_crossed"
)

func said(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (p *probe) call(name string) { p.calls = append(p.calls, name) }

func (p *probe) dependencies() Dependencies {
	return Dependencies{Ledger: p, Renew: func(context.Context) error { p.call("renew"); return p.renew },
		Engine: func() capability.SettingsEngine { return p }, Sizes: func() client.MutationDigester { return sizes{p: p} },
		Valid: func(id string) bool { return id != "" && !strings.Contains(id, " ") }}
}

func (p *probe) service() *Edits { return New(p.dependencies()) }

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
func (p *probe) Open(_ context.Context, operation string, generation uint64, publication connector.Publication) (capability.SettingsExecution, error) {
	p.call("open")
	p.under = publication
	if p.open != nil || operation != "op" || generation != 3 {
		return nil, p.open
	}
	return execution{p}, nil
}
func (p *probe) Reader(operation string, generation uint64) (repo.SettingsObserver, error) {
	p.call("reader")
	if p.observer != nil || operation != "op" || generation != 3 {
		return nil, p.observer
	}
	return retained{p}, nil
}

// sizes is the encoder of the probe's request.
type sizes struct {
	client.MutationDigester
	p *probe
}

func (s sizes) RequestSize(client.MutationDigestInput) (int, error) {
	s.p.call("bound")
	return s.p.size, s.p.bound
}

type execution struct{ p *probe }

func (e execution) Execute(_ context.Context, workspace string, edit mutation.Edit) (*mutation.Outcome, error) {
	e.p.call("execute")
	e.p.edited = edit
	if e.p.execute != nil || workspace != "work" {
		return nil, e.p.execute
	}
	return e.p.answer, nil
}
func (e execution) Observer() repo.SettingsObserver { return retained(e) }

// retained is what the record may keep: never the execution itself.
type retained struct{ p *probe }

func (e retained) Observe(_ context.Context, q repo.SettingsObservation) (*mutation.Outcome, error) {
	e.p.call("observe")
	if e.p.observe != nil || q != (repo.SettingsObservation{OperationID: "op", Workspace: "work", Path: "note.md", Generation: 3}) {
		return nil, e.p.observe
	}
	return e.p.answer, nil
}

func completed(publication string) *mutation.Outcome {
	before := strings.Repeat("a", 64)
	return &mutation.Outcome{OperationID: "op", WorkspaceID: "work", ComputerGeneration: 3, Phase: "completed", Publication: publication,
		Receipt: &mutation.EffectReceipt{Operation: "edit", RelativePath: "note.md", Bytes: 3, Replacements: 1, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)}}
}

func ended(phase, code, publication string) *mutation.Outcome {
	out := completed(publication)
	out.Phase, out.Receipt, out.Failure = phase, nil, &mutation.OutcomeFailure{Code: code, Source: "operation-store"}
	return out
}

var selected = capability.EditSelection{OperationID: "op", ComputerGeneration: 3}

func input() capability.EditInput {
	return capability.EditInput{WorkspaceID: "work",
		Operation: mutation.Edit{RelativePath: "note.md", ExpectedSHA256: strings.Repeat("a", 64), Edits: []mutation.TextEdit{{OldText: "old", NewText: "new"}}},
		Authority: connector.Publication{Fence: "2", StoreRevision: "3", SettingsRevision: "4", Generation: "3", ApprovalDigest: strings.Repeat("c", 64), PublishOperationID: "publish"}}
}

// An owner without one of its ports refuses, and so does an ended call.
func TestEditsRefuseWithoutTheirPorts(t *testing.T) {
	p := &probe{}
	for name, drop := range map[string]func(*Dependencies){
		"all":    func(d *Dependencies) { *d = Dependencies{} },
		"ledger": func(d *Dependencies) { d.Ledger = nil },
		"renew":  func(d *Dependencies) { d.Renew = nil },
		"engine": func(d *Dependencies) { d.Engine = nil },
		"sizes":  func(d *Dependencies) { d.Sizes = nil },
		"valid":  func(d *Dependencies) { d.Valid = nil },
	} {
		d := p.dependencies()
		drop(&d)
		_, edited := New(d).Execute(context.Background(), selected, input())
		_, observed := New(d).Observe(context.Background(), selected, observation)
		if said(edited) != invalidCode || said(observed) != invalidCode {
			t.Error(name, edited, observed)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, edited := p.service().Execute(cancelled, selected, input())
	_, observed := p.service().Observe(cancelled, selected, observation)
	if said(edited) != invalidCode || said(observed) != invalidCode || len(p.calls) != 0 {
		t.Fatal("ended call", edited, observed, p.calls)
	}
}

// A lost digester refuses an edit before anything is asked, and hides nothing of
// an edit that was already made.
func TestALostDigesterRefusesOnlyTheEdit(t *testing.T) {
	p := &probe{answer: completed("durable")}
	p.record = repo.SettingsRecord{Found: true, Read: ledger.SettingsReadable, Observer: retained{p}}
	d := p.dependencies()
	d.Sizes = func() client.MutationDigester { return nil }
	if out, err := New(d).Execute(context.Background(), selected, input()); out != nil || said(err) != invalidCode || len(p.calls) != 0 {
		t.Fatal("edit", out, err, p.calls)
	}
	if out, err := New(d).Observe(context.Background(), selected, observation); err != nil || out != p.answer {
		t.Fatal("observation", out, err)
	}
}

func TestDisclosedKeepsTheEnginesError(t *testing.T) {
	cause := errors.New("cause")
	if out, err := disclosed(mutation.Asked{}, completed("durable"), cause); out != nil || err != cause {
		t.Fatal(out, err)
	}
	if out, err := disclosed(mutation.Asked{}, completed("durable"), nil); out != nil || said(err) != crossedCode {
		t.Fatal(out, err)
	}
}
