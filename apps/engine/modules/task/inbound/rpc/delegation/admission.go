package delegation

import (
	"context"
	"errors"

	delegationsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/delegation"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	admissionct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/admission"
)

type entry uint8

const (
	selectedTurn entry = iota
	activeTurn
	retainedRead
)

// Retained reads need no current turn. Polling needs an active one.
func enter[T any](ctx context.Context, g *Ingress, policy entry, run func() (*T, error)) (*T, error) {
	if err := ctx.Err(); err != nil {
		return nil, failure(err)
	}
	if g == nil || g.control == nil || g.observation == nil || g.admission == nil {
		return nil, &Failure{Code: "TASK_UNAVAILABLE"}
	}
	if policy != retainedRead {
		if err := g.selectedAdmission(ctx, policy == activeTurn); err != nil {
			return nil, err
		}
	}
	out, err := run()
	if err != nil {
		return nil, failure(err)
	}
	return out, nil
}

func (g *Ingress) selectedAdmission(ctx context.Context, requireActive bool) error {
	err := g.admission.WithCurrent(ctx, func(b *admissionct.Binding) error {
		var current *task.CurrentBinding
		if b != nil {
			current = &task.CurrentBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}
		}
		_, err := g.judge.Admit(ctx, delegationsvc.AdmitQuery{Current: current, Active: requireActive})
		switch {
		case errors.Is(err, task.ErrState):
			return &Failure{Code: "TASK_STATE_REFUSED"}
		case errors.Is(err, task.ErrIdentity):
			return &Failure{Code: "TASK_IDENTITY_MISMATCH"}
		}
		return err
	})
	if err != nil {
		if own, ok := refusalCode(err); ok {
			return &Failure{Code: own}
		}
		return failure(err)
	}
	return nil
}
