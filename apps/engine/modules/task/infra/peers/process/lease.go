package process

import (
	"context"

	computer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Contract is Computer's published process contract, named for the Task code
// that holds one without importing Computer.
type Contract = computer.Contract

// Lease is the one Computer execution that composition admitted for a selected
// operation, as Task sees it: the correlation to check and the published process
// contract over that SAME execution. It grants nothing by itself.
type Lease struct {
	Scope       task.AdmissionBinding
	AuthorityID string
	Open        func() (*computer.Contract, error)
}

// Admission is Computer's published admission of one selected operation's shell
// execution.
type Admission interface {
	Admit(context.Context) (*computer.Lease, error)
}

// Admit maps that admission onto the lease Task checks. The process contract it
// opens is over the execution just admitted.
func Admit(admission Admission) func(context.Context) (Lease, error) {
	return func(ctx context.Context) (Lease, error) {
		out, err := admission.Admit(ctx)
		if err != nil {
			return Lease{}, err
		}
		return Lease{AuthorityID: out.AuthorityID, Open: out.Open,
			Scope: task.AdmissionBinding{OwnerID: out.OwnerID, SessionID: out.SessionID, TaskID: out.TaskID, TaskEpoch: out.TaskEpoch, ParticipantID: out.ParticipantID, TurnID: out.TurnID}}, nil
	}
}

// Open adapts the published contract of one admitted lease to its exact selection.
func Open(lease Lease, s Selection) (*Client, error) {
	if lease.Open == nil {
		return nil, task.ErrUnavailable
	}
	contract, err := lease.Open()
	if err != nil {
		return nil, err
	}
	return New(contract, s)
}
