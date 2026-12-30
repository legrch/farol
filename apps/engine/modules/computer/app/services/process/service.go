package process

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

const MaximumOutput = processdomain.MaximumOutput

const WindowBytes = processdomain.WindowBytes

type Failure struct {
	NativeRefusalReason NativeRefusalReason
	Code                string
	Unknown             bool
}

func (e *Failure) Error() string { return e.Code }

func fail(code string, unknown bool) error { return &Failure{Code: code, Unknown: unknown} }

type State = processdomain.State

const (
	Running  = processdomain.Running
	Terminal = processdomain.Terminal
	Exited   = processdomain.Exited
	Unknown  = processdomain.Unknown
)

type Service struct {
	lease                                                  Execution
	background                                             Execution
	prepared                                               Prepared
	preparer                                               InvocationPreparer
	scope                                                  Scope
	connector                                              *ConnectorReservationScope
	invocation                                             *Invocation
	reservations                                           Reservation
	gate                                                   Gate
	clock                                                  port.Clock
	intent                                                 Intent
	pending, started, uncertain, terminal, cancelAttempted bool
	handle                                                 string
	child                                                  Child
	refusal                                                error
	cancellation                                           *CancelReceipt
	cancelFailure                                          error
	completionAttempted, completionPending, completed      bool
	completionOwner                                        *ownedSelection
	completionFailure                                      error
	// recorded: the journal held the operation before this engine reserved it,
	// so the engine never had a child.
	recorded bool
	// spawning: the producer was asked for the child.
	spawning bool
}

// New captures one already selected operation. Callers cannot replace its
// lease, prepared launch, deadline, task/turn or participant on reconnect.
func New(operationID string, lease Execution, prepared Prepared, reservations Reservation, gate Gate, clock port.Clock) (*Service, error) {
	if !identifier(operationID) || lease == nil || prepared == nil || reservations == nil || gate == nil || clock == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	binding := lease.Binding()
	seal := prepared.Seal()
	deadline := lease.Deadline()
	if !identifier(binding.OwnerID) || !identifier(binding.SessionID) || !identifier(binding.TaskID) || !identifier(binding.ParticipantID) || !identifier(binding.TurnID) || !seal.Valid() || deadline.UnixMilli() <= 0 {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	return &Service{lease: lease, prepared: prepared, reservations: reservations, gate: gate, clock: clock,
		intent: Intent{OperationID: operationID, Binding: binding, Seal: seal, Deadline: deadline}}, nil
}
