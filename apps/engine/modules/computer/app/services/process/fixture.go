package process

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Fixture is a test seam: it builds an Attempt in a given state, and Inspect
// and Edit read and change one, so composition tests can stage ledger
// records without the engine. Production never constructs it. A nil channel
// stays nil.
type Fixture struct {
	Owner                                       capability.Slot
	Generation                                  uint64
	Origin                                      processdomain.ConnectorScope
	Service                                     *Service
	Workspace                                   client.ObservationWorkspace
	Capturing, PublishAttempted                 bool
	Cancelling, CancelUnknown                   bool
	Result                                      *TerminalResult
	Publication                                 string
	PublicationDone, CancelDone, CollectionDone chan struct{}
	CollectionErr                               error
	AuditCommand                                AuditCommand
	AuditDone                                   chan struct{}
}

// Attempt is a new attempt in the fixture's state.
func (f Fixture) Attempt() *Attempt {
	p := &Attempt{auditOnce: make(chan struct{}, 1), auditLock: make(chan struct{}, 1), auditDone: make(chan struct{})}
	f.write(p)
	return p
}

// Inspect is a test seam: the attempt's state. The caller holds the ledger
// Gate.
func Inspect(p *Attempt) Fixture {
	return Fixture{Owner: p.owner, Generation: p.generation, Origin: p.execution.Origin, Service: p.service, Workspace: p.workspace,
		Capturing: p.capturing, PublishAttempted: p.execution.Attempted, Cancelling: p.cancelling, CancelUnknown: p.cancelUnknown,
		Result: p.execution.Result, Publication: p.execution.Publication, PublicationDone: p.publicationDone, CancelDone: p.cancelDone,
		CollectionDone: p.collectionDone, CollectionErr: p.collectionErr, AuditCommand: p.auditCommand, AuditDone: p.auditDone}
}

// Edit is a test seam: it changes the attempt's state in place, writing
// only the fields change changed. The caller holds the ledger Gate.
func Edit(p *Attempt, change func(*Fixture)) {
	before := Inspect(p)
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

func (f Fixture) write(p *Attempt) {
	p.owner, p.generation, p.execution.Origin, p.service, p.workspace = f.Owner, f.Generation, f.Origin, f.Service, f.Workspace
	p.capturing, p.execution.Attempted, p.cancelling, p.cancelUnknown = f.Capturing, f.PublishAttempted, f.Cancelling, f.CancelUnknown
	p.execution.Result, p.execution.Publication, p.publicationDone, p.cancelDone = f.Result, f.Publication, f.PublicationDone, f.CancelDone
	p.collectionDone, p.collectionErr, p.auditCommand = f.CollectionDone, f.CollectionErr, f.AuditCommand
	if f.AuditDone != nil {
		p.auditDone = f.AuditDone
	}
}
