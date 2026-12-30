package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder/command"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Attempt is one original connector process operation: the slot that
// started it, its engine, collection, publication, cancellation and audit.
// The ledger Gate guards every field except the audit fields, which the
// attempt's own audit locks guard.
type Attempt struct {
	startedAt               int64
	handle                  string
	full                    bool
	inputOpen, inputUnknown bool
	inputDone               chan struct{}
	sequence                uint32
	owner                   capability.Slot
	participant             string
	endStart                context.CancelFunc
	generation              uint64
	execution               command.Execution
	service                 *Service
	workspace               client.ObservationWorkspace
	capturing               bool
	publicationDone         chan struct{}
	cancelling              bool
	cancelUnknown           bool
	cancelDone              chan struct{}
	collectionDone          chan struct{}
	collectionErr           error
	auditCommand            AuditCommand
	// released: the output is in the store only. The result then holds the facts
	// without it, and service is gone.
	released *released
	// earlier: the operation was recorded before this attempt, which therefore
	// owns no child.
	earlier bool
	// auditOnce and auditLock are one-slot locks: the first projects the
	// audit details once, the second guards the four fields after it.
	auditOnce      chan struct{}
	auditStarted   bool
	auditDone      chan struct{}
	auditLock      chan struct{}
	auditFinal     bool
	auditDetails   process.AuditDetails
	auditAvailable bool
}

func newAttempt(owner capability.Slot, generation uint64, participant string, command AuditCommand) *Attempt {
	return &Attempt{owner: owner, generation: generation, participant: participant, collectionDone: make(chan struct{}), auditCommand: command,
		auditOnce: make(chan struct{}, 1), auditLock: make(chan struct{}, 1), auditDone: make(chan struct{})}
}

// original is the operation's attempt as the owner of a child, and whether
// this root owns the operation at all. The caller holds the ledger Gate.
func original(held repo.LedgerHeld[*Attempt], operation string) (*Attempt, bool) {
	if held.Entry(operation).Earlier {
		return nil, false
	}
	return held.Attempt(operation)
}

// Read accessors; the caller holds the ledger Gate.

// Earlier reports that the journal held the operation before this attempt.
func (p *Attempt) Earlier() bool { return p != nil && p.earlier }

// Generation is the Computer generation the attempt was admitted under.
func (p *Attempt) Generation() uint64 { return p.generation }

// CollectionDone is closed once the original child's collection ended.
func (p *Attempt) CollectionDone() <-chan struct{} { return p.collectionDone }

// CollectionErr is the collection's uncertainty, if any.
func (p *Attempt) CollectionErr() error { return p.collectionErr }

// CancelUnknown reports an uncertain cancellation.
func (p *Attempt) CancelUnknown() bool { return p.cancelUnknown }

// Publication is the acknowledged digest of the published result.
func (p *Attempt) Publication() string { return p.execution.Publication }

// Result is the retained original terminal result, if captured.
func (p *Attempt) Result() *TerminalResult { return p.execution.Result }

// hasService reports that the attempt's engine was constructed.
func (p *Attempt) hasService() bool { return p.service != nil || p.released != nil }

// Process is the attempt as the ledger's rules read it. Settlement is
// qualified retained state, never a lack of telemetry.
func (p *Attempt) Process() ledger.Process {
	facts := ledger.Process{ParticipantID: p.participant, Full: p.full, Result: p.execution.Result != nil, Service: p.hasService(), Published: p.execution.Publication != "",
		InputUnknown: p.inputUnknown, CollectionFailed: p.collectionErr != nil, CancelUnknown: p.cancelUnknown, Released: p.released != nil}
	if p.collectionDone != nil {
		facts.Collection = p.collectionDone
	}
	if r := p.execution.Result; r != nil {
		facts.GroupConfirmed = r.Observation.GroupCleanup == process.CleanupConfirmed
		facts.DescendantConfirmed = r.Observation.DescendantCleanup == process.CleanupConfirmed
		facts.Write = r.Intent.Seal.Write
	}
	if p.inputUnknown || p.cancelUnknown || p.collectionErr != nil || p.execution.Unacknowledged() || p.collectionDone == nil {
		facts.Unknown = true
		return facts
	}
	collecting := false
	select {
	case <-p.collectionDone:
	default:
		collecting = true
	}
	facts.Busy = p.inputDone != nil || p.cancelling || p.capturing || collecting
	return facts
}
