package edit

import (
	"context"
	"errors"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// probe records every port call of one edit or observation in order.
type editProbe struct {
	calls []string

	early    ledger.Refusal
	refusal  ledger.Refusal
	renew    error
	admit    error
	bound    error
	open     error
	execute  error
	observe  error
	answer   *mutation.Outcome
	record   repoport.SettingsRecord
	read     error
	observer error
	size     int

	edited   mutation.Edit
	under    identity.Publication
	outcomes []ledger.Outcome
	retained []repoport.SettingsObserver
	settled  []ledger.Edit
}

const (
	invalidCode = "COMPUTER_INVALID_REQUEST (contract)"
	busyCode    = "COMPUTER_MUTATION_IN_PROGRESS (operation-store)"
	usedCode    = "settings_mutation_attempt_consumed"
	crossedCode = "settings_mutation_result_crossed"
)

func editSaid(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (p *editProbe) call(name string) {
	p.calls = append(p.calls, name)
}

func (p *editProbe) dependencies() Deps {
	return Deps{
		Ledger: p,
		Renew:  refreshStub(func(context.Context) error { p.call("renew"); return p.renew }),
		Engine: engineStub(func() capabilityport.SettingsEngine { return p }),
		Sizes:  digestStub(func() clientport.MutationDigester { return editSizes{p: p} }),
	}
}

func (p *editProbe) service() *Capability {
	return New(p.dependencies())
}

func (p *editProbe) CheckEdit(context.Context) (ledger.Refusal, error) {
	p.call("check")
	return p.early, nil
}
func (p *editProbe) AdmitEdit(_ context.Context, params repoport.EditParams) (*repoport.AdmitEditResult, error) {
	p.call("admit " + params.Operation + " " + params.Edit.Workspace + " " + params.Edit.Path)
	if p.admit != nil || p.refusal != ledger.Admitted {
		return &repoport.AdmitEditResult{
			Refusal:   p.refusal,
			Admission: nil,
		}, p.admit
	}
	return &repoport.AdmitEditResult{
		Refusal:   ledger.Admitted,
		Admission: p,
	}, nil
}
func (p *editProbe) Finish(_ context.Context, params repoport.SettingsFinishParams) {
	p.call("finish")
	p.outcomes, p.retained = append(p.outcomes, params.Outcome), append(p.retained, params.Observer)
}
func (p *editProbe) ReadEdit(context.Context, repoport.EditParams) (repoport.SettingsRecord, error) {
	p.call("read")
	return p.record, p.read
}
func (p *editProbe) SettleEdit(_ context.Context, params repoport.EditParams) error {
	p.call("settle")
	p.settled = append(p.settled, params.Edit)
	return nil
}
func (p *editProbe) Open(_ context.Context, params capabilityport.SettingsOpenParams) (capabilityport.SettingsExecution, error) {
	p.call("open")
	p.under = params.Publication
	if p.open != nil || params.Operation != "op" || params.Generation != 3 {
		return nil, p.open
	}
	return editExecution{p}, nil
}
func (p *editProbe) Reader(params capabilityport.ReaderParams) (repoport.SettingsObserver, error) {
	p.call("reader")
	if p.observer != nil || params.Operation != "op" || params.Generation != 3 {
		return nil, p.observer
	}
	return editRetained{p}, nil
}

// sizes is the encoder of the probe's request.
type editSizes struct {
	clientport.MutationDigester
	p *editProbe
}

func (s editSizes) RequestSize(clientport.MutationDigestInput) (int, error) {
	s.p.call("bound")
	return s.p.size, s.p.bound
}

type editExecution struct {
	p *editProbe
}

func (e editExecution) Execute(_ context.Context, params capabilityport.SettingsExecutionExecuteParams) (*mutation.Outcome, error) {
	e.p.call("execute")
	e.p.edited = params.Edit
	if e.p.execute != nil || params.Workspace != "work" {
		return nil, e.p.execute
	}
	return e.p.answer, nil
}
func (e editExecution) Observer() repoport.SettingsObserver {
	return editRetained(e)
}

// retained is what the record may keep: never the execution itself.
type editRetained struct {
	p *editProbe
}

func (e editRetained) ObserveEdit(_ context.Context, q repoport.SettingsObservation) (*mutation.Outcome, error) {
	e.p.call("observe")
	if e.p.observe != nil || q != (repoport.SettingsObservation{
		OperationID: "op",
		Workspace:   "work",
		Path:        "note.md",
		Generation:  3,
	}) {
		return nil, e.p.observe
	}
	return e.p.answer, nil
}

func editCompleted(publication string) *mutation.Outcome {
	before := strings.Repeat("a", 64)
	return &mutation.Outcome{
		OperationID:        "op",
		WorkspaceID:        "work",
		ComputerGeneration: 3,
		Phase:              "completed",
		Publication:        publication,
		Receipt: &mutation.Receipt{
			Operation:    "edit",
			RelativePath: "note.md",
			Bytes:        3,
			Replacements: 1,
			BeforeSHA256: &before,
			AfterSHA256:  strings.Repeat("b", 64),
		},
	}
}

func editEnded(phase, code, publication string) *mutation.Outcome {
	out := editCompleted(publication)
	out.Phase, out.Receipt, out.Failure = phase, nil, &mutation.Failure{
		Code:   code,
		Source: "operation-store",
	}
	return out
}

var editSelected = mutation.SettingsSelection{
	OperationID:        "op",
	ComputerGeneration: 3,
}

func editInput() capabilityport.EditInput {
	return capabilityport.EditInput{WorkspaceID: "work",
		Operation: mutation.Edit{
			RelativePath:   "note.md",
			ExpectedSHA256: strings.Repeat("a", 64),
			Edits: []mutation.TextEdit{{
				OldText: "old",
				NewText: "new",
			}},
		},
		Authority: identity.Publication{
			Fence:              "2",
			StoreRevision:      "3",
			SettingsRevision:   "4",
			Generation:         "3",
			ApprovalDigest:     strings.Repeat("c", 64),
			PublishOperationID: "publish",
		}}
}

// An owner without one of its ports refuses, and so does an ended call.
func TestEditsRefuseWithoutTheirPorts(t *testing.T) {
	p := &editProbe{}
	for name, drop := range map[string]func(*Deps){
		"all":    func(d *Deps) { *d = Deps{} },
		"ledger": func(d *Deps) { d.Ledger = nil },
		"renew":  func(d *Deps) { d.Renew = nil },
		"engine": func(d *Deps) { d.Engine = nil },
		"sizes":  func(d *Deps) { d.Sizes = nil },
	} {
		d := p.dependencies()
		drop(&d)
		_, edited := New(d).Execute(context.Background(), capabilityport.SettingsEditsExecuteParams{
			Selected: editSelected,
			Input:    editInput(),
		})
		_, observed := New(d).Observe(context.Background(), capabilityport.SettingsEditsObserveParams{
			Selected:    editSelected,
			Observation: editObservation,
		})
		if editSaid(edited) != invalidCode || editSaid(observed) != invalidCode {
			t.Error(name, edited, observed)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, edited := p.service().Execute(cancelled, capabilityport.SettingsEditsExecuteParams{
		Selected: editSelected,
		Input:    editInput(),
	})
	_, observed := p.service().Observe(cancelled, capabilityport.SettingsEditsObserveParams{
		Selected:    editSelected,
		Observation: editObservation,
	})
	if editSaid(edited) != invalidCode || editSaid(observed) != invalidCode || len(p.calls) != 0 {
		t.Fatal("ended call", edited, observed, p.calls)
	}
}

// A lost digester refuses an edit before anything is asked, and hides nothing of
// an edit that was already made.
func TestALostDigesterRefusesOnlyTheEdit(t *testing.T) {
	p := &editProbe{answer: editCompleted("durable")}
	p.record = repoport.SettingsRecord{
		Found:    true,
		Read:     ledger.SettingsReadable,
		Observer: editRetained{p},
	}
	d := p.dependencies()
	d.Sizes = digestStub(func() clientport.MutationDigester { return nil })
	if out, err := New(d).Execute(context.Background(), capabilityport.SettingsEditsExecuteParams{
		Selected: editSelected,
		Input:    editInput(),
	}); out != nil || editSaid(err) != invalidCode || len(p.calls) != 0 {
		t.Fatal("edit", out, err, p.calls)
	}
	if out, err := New(d).Observe(context.Background(), capabilityport.SettingsEditsObserveParams{
		Selected:    editSelected,
		Observation: editObservation,
	}); err != nil || out != p.answer {
		t.Fatal("observation", out, err)
	}
}

func TestDisclosedKeepsTheEnginesError(t *testing.T) {
	cause := errors.New("cause")
	if out, err := disclosed(mutation.Asked{}, editCompleted("durable"), cause); out != nil || err != cause {
		t.Fatal(out, err)
	}
	if out, err := disclosed(mutation.Asked{}, editCompleted("durable"), nil); out != nil || editSaid(err) != crossedCode {
		t.Fatal(out, err)
	}
}

type refreshStub func(ctx context.Context) error

func (f refreshStub) Refresh(ctx context.Context) error {
	return f(ctx)
}

type engineStub func() capabilityport.SettingsEngine

func (f engineStub) SettingsEngine() capabilityport.SettingsEngine {
	return f()
}

type digestStub func() clientport.MutationDigester

func (f digestStub) Sizes() clientport.MutationDigester {
	return f()
}

func (engineStub) Sizes() clientport.MutationDigester {
	panic("unexpected digester")
}
func (digestStub) SettingsEngine() capabilityport.SettingsEngine {
	panic("unexpected engine")
}
