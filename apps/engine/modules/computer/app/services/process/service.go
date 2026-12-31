package process

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

const MaximumOutput = processdomain.MaximumOutput

const windowBytes = processdomain.WindowBytes

func refuse(code string) error { return &processdomain.Failure{Code: code} }

func uncertain() error { return &processdomain.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true} }

func fail(code string, unknown bool) error {
	return &processdomain.Failure{Code: code, Unknown: unknown}
}

type Service struct {
	lease                                                  capability.Execution
	background                                             capability.Execution
	prepared                                               client.Prepared
	connector                                              *processdomain.ConnectorScope
	reservations                                           repo.ProcessReservation
	gate                                                   Gate
	clock                                                  port.Clock
	intent                                                 processdomain.Intent
	pending, started, uncertain, terminal, cancelAttempted bool
	handle                                                 string
	child                                                  client.Child
	refusal                                                error
	cancellation                                           *client.CancelReceipt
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
func New(operationID string, lease capability.Execution, prepared client.Prepared, reservations repo.ProcessReservation, gate Gate, clock port.Clock) (*Service, error) {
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
		intent: processdomain.Intent{OperationID: operationID, Binding: binding, Seal: seal, Deadline: deadline}}, nil
}
