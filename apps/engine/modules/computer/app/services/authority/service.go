// Package authority owns the change of the Computer's authority: whether a
// change may run now, the stop of the connector where it must be stopped, the
// durable record of each step of that stop, the stopped settings and the change
// itself. Every answer is done, refused (the change is not applied and nothing
// of the change itself was written or sent) or unknown. A drain may have stopped
// the connector and written the stopped settings before its change is refused or
// lost: the answer says both apart. Unknown is never retried and no step is
// repeated: the stop journal says where it stood.
//
// Every stop is made by the one owner of the connector's stops (app/services/
// start): the halt of a running connector, under whose turn the journal is
// handed its stop, and the lifecycle's Stop of an idle one.
//
// One reservation admits one holder at a time and is only ever tried, never
// waited for: a second is refused at once. The order of the locks is: the
// reservation, then the connector's slot, then the turn of a halt, then one at
// a time the settings owner's turn (inside which the stop journal's lock is
// taken), the stop journal's, the lifecycle's, the connector's or the receipt's
// own. mu guards
// the holder alone and is held across no call. Because nothing waits for the
// reservation, an owner that asks for it under a lock of its own cannot
// deadlock; the connector key owner asks for it before its gate. names guards
// the holds that the desktop keeps by name, and is let go before one of them is
// given back. Inside the settings turn this service is called back only to
// record the intent and to say whether the stop may write, and neither takes the
// reservation or mu.
package authority

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Status is what became of one command.
type Status = connector.RecordStatus

const (
	Done    = connector.RecordDone
	Refused = connector.RecordRefused
	Unknown = connector.RecordUnknown
)

// The codes of the answers, as the desktop has always spelled them.
const (
	codeInput       = "SETTINGS_INPUT_INVALID"
	codeUnavailable = "SETTINGS_UNAVAILABLE"
	codeWrite       = "SETTINGS_WRITE_FAILED"
	codeTransition  = "AUTHORITY_CHANGE_IN_PROGRESS"
	codeUnconfirmed = "CONNECTOR_STOP_UNCONFIRMED"
	codeRunning     = "CONNECTOR_ALREADY_RUNNING"
	// An original stop that this core could not finish restricts it. Waiting
	// changes nothing: the next core is not bound by it.
	codeStopUnfinished = "AUTHORITY_STOP_UNFINISHED"
	// codeWork refuses an update over work that is under way.
	codeWork = "UPDATE_WORK_PENDING"
)

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// Outcome is the answer to one command, with the document as it then stands.
type Outcome struct {
	Status   Status
	Code     string
	Document *document.Object
}

// Dependencies are the owners around one change.
type Dependencies struct {
	Records    capability.AuthorityRecords
	Stops      capability.OriginalStops
	Continuity capability.WorkspaceContinuity
	Lifecycle  capability.ExecutionLifecycle
	Connector  capability.ExecutionConnector
	Receipts   repo.VerificationReceipt
	Desktop    capability.AuthorityDesktop
	// Changes and Folders make what an admitted command of the owner asks for.
	Changes capability.AuthorityChanges
	Folders capability.AuthorityFolders
	// Codex checks what a command names before that is admitted.
	Codex capability.AuthorityCodex
	// Slot is the connector's one task as a check holds it.
	Slot capability.CheckSlot
	// Executing reports a command of the connector that runs on after its start was
	// answered, or whose end is not known.
	Executing func() bool
	// Commanded is told as a command of the owner begins, and as it was answered.
	Commanded func(ctx context.Context, answered bool)
	// HandedOff says whether a handed-off task is unfinished: none, some or
	// unknown. It is nil in a launch that cannot tell.
	HandedOff func() string
	Now       func() time.Time
	// NewID names an original stop, each of its effects and a hold.
	NewID func() string
	// AfterFunc is the context function of that name, injected because this layer
	// may not reach it. It ends a hold with its connection.
	AfterFunc func(context.Context, func()) (stop func() bool)
}

// Service is the one owner of a change of the Computer's authority.
type Service struct {
	deps Dependencies
	// mu guards the reservation: the token of the hold that has it, zero where
	// it is free, the tokens given out, and who holds it for what.
	mu             gate
	current, holds uint64
	holder         Holder
	running        admission.Command
	// names guards the holds given out by name.
	names gate
	named map[string]*named
}

// New composes the owner. Nothing is read or written.
func New(deps Dependencies) *Service {
	return &Service{deps: deps, mu: make(gate, 1), names: make(gate, 1), named: map[string]*named{}}
}

func (s *Service) answer(ctx context.Context, status Status, code string) Outcome {
	var shown *document.Object
	if s.deps.Records != nil {
		shown = s.deps.Records.Current(ctx)
	}
	return Outcome{Status: status, Code: code, Document: shown}
}

func (s *Service) refused(ctx context.Context, code string) Outcome {
	return s.answer(ctx, Refused, code)
}

func (s *Service) unknown(ctx context.Context, code string) Outcome {
	return s.answer(ctx, Unknown, code)
}
