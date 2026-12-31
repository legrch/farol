package process

import processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"

// Fixture is a test seam: it builds an Attempt in a given state, and Inspect
// reads the waits of one that no operation shows, so composition tests can
// stage ledger records without the engine. Production never constructs it. A
// nil channel stays nil.
type Fixture struct {
	Capturing, PublishAttempted           bool
	Cancelling, CancelUnknown             bool
	Result                                *processdomain.Completion
	Publication                           string
	CancelDone, CollectionDone, AuditDone chan struct{}
	CollectionErr                         error
}

// Attempt is a new attempt in the fixture's state.
func (f Fixture) Attempt() *Attempt {
	p := &Attempt{capturing: f.Capturing, cancelling: f.Cancelling, cancelUnknown: f.CancelUnknown,
		cancelDone: f.CancelDone, collectionDone: f.CollectionDone, collectionErr: f.CollectionErr,
		auditOnce: make(chan struct{}, 1), auditLock: make(chan struct{}, 1), auditDone: f.AuditDone}
	if p.auditDone == nil {
		p.auditDone = make(chan struct{})
	}
	p.execution.Attempted, p.execution.Result, p.execution.Publication = f.PublishAttempted, f.Result, f.Publication
	return p
}

// Inspect is a test seam: the attempt's waits for its cancel and its audit
// details, and whether its cancellation is uncertain. The caller holds the
// ledger Gate.
func Inspect(p *Attempt) Fixture {
	return Fixture{CancelUnknown: p.cancelUnknown, CancelDone: p.cancelDone, AuditDone: p.auditDone}
}
