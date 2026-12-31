package process

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// staged is the state of an attempt as the tests of this package set and read
// it. A nil channel stays nil.
type staged struct {
	Owner                                       capability.Slot
	Generation                                  uint64
	Origin                                      processdomain.ConnectorScope
	Service                                     capability.Process
	Workspace                                   client.ObservationWorkspace
	Capturing, PublishAttempted                 bool
	Cancelling, CancelUnknown                   bool
	Result                                      *processdomain.Completion
	Publication                                 string
	PublicationDone, CancelDone, CollectionDone chan struct{}
	CollectionErr                               error
	AuditCommand                                output.CommandExcerpt
	AuditDone                                   chan struct{}
}

// Attempt is a new attempt in the staged state.
func (f staged) Attempt() *Attempt {
	p := Fixture{}.Attempt()
	f.write(p)
	return p
}

// inspectAttempt is the attempt's state. The caller holds the ledger Gate.
func inspectAttempt(p *Attempt) staged {
	return staged{Owner: p.owner, Generation: p.generation, Origin: p.execution.Origin, Service: p.service, Workspace: p.workspace,
		Capturing: p.capturing, PublishAttempted: p.execution.Attempted, Cancelling: p.cancelling, CancelUnknown: p.cancelUnknown,
		Result: p.execution.Result, Publication: p.execution.Publication, PublicationDone: p.publicationDone, CancelDone: p.cancelDone,
		CollectionDone: p.collectionDone, CollectionErr: p.collectionErr, AuditCommand: p.auditCommand, AuditDone: p.auditDone}
}

// editAttempt changes the attempt's state in place, writing only the fields
// change changed. The caller holds the ledger Gate.
func editAttempt(p *Attempt, change func(*staged)) {
	before := inspectAttempt(p)
	after := before
	change(&after)
	set(&p.owner, before.Owner, after.Owner)
	set(&p.generation, before.Generation, after.Generation)
	set(&p.execution.Origin, before.Origin, after.Origin)
	set(&p.service, before.Service, after.Service)
	set(&p.workspace, before.Workspace, after.Workspace)
	set(&p.capturing, before.Capturing, after.Capturing)
	set(&p.execution.Attempted, before.PublishAttempted, after.PublishAttempted)
	set(&p.cancelling, before.Cancelling, after.Cancelling)
	set(&p.cancelUnknown, before.CancelUnknown, after.CancelUnknown)
	set(&p.execution.Result, before.Result, after.Result)
	set(&p.execution.Publication, before.Publication, after.Publication)
	set(&p.publicationDone, before.PublicationDone, after.PublicationDone)
	set(&p.cancelDone, before.CancelDone, after.CancelDone)
	set(&p.collectionDone, before.CollectionDone, after.CollectionDone)
	set(&p.collectionErr, before.CollectionErr, after.CollectionErr)
	set(&p.auditCommand, before.AuditCommand, after.AuditCommand)
	set(&p.auditDone, before.AuditDone, after.AuditDone)
}

func set[T comparable](field *T, before, after T) {
	if before != after {
		*field = after
	}
}

func (f staged) write(p *Attempt) {
	p.owner, p.generation, p.execution.Origin, p.service, p.workspace = f.Owner, f.Generation, f.Origin, f.Service, f.Workspace
	p.capturing, p.execution.Attempted, p.cancelling, p.cancelUnknown = f.Capturing, f.PublishAttempted, f.Cancelling, f.CancelUnknown
	p.execution.Result, p.execution.Publication, p.publicationDone, p.cancelDone = f.Result, f.Publication, f.PublicationDone, f.CancelDone
	p.collectionDone, p.collectionErr, p.auditCommand = f.CollectionDone, f.CollectionErr, f.AuditCommand
	if f.AuditDone != nil {
		p.auditDone = f.AuditDone
	}
}

func TestFixtureRoundTripsAttemptState(t *testing.T) {
	done := make(chan struct{})
	result := &processdomain.Completion{}
	p := Fixture{Publication: "digest", Result: result, CollectionDone: done, CollectionErr: errors.New("x"), Cancelling: true}.Attempt()
	if p.Publication() != "digest" || p.Result() != result || p.CollectionDone() != done || !p.cancelling || p.CollectionErr() == nil {
		t.Fatal("fixture state lost", inspectAttempt(p))
	}
	if got := (Fixture{Capturing: true, CancelUnknown: true, PublishAttempted: true}).Attempt(); !got.capturing || !got.cancelUnknown || !got.execution.Attempted {
		t.Fatal("fixture flags lost", inspectAttempt(got))
	}
	if p.auditOnce == nil || p.auditLock == nil || (Fixture{}).Attempt().collectionDone != nil {
		t.Fatal("fixture attempt locks or channels differ from the fixture")
	}
	if got := Inspect(p); got.AuditDone != p.auditDone || got.CancelDone != nil {
		t.Fatal("inspection differs from the attempt")
	}
}
