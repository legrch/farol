package intent

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/infra/peer/admission"
)

// owner is the one captured read admission of the Facade that minted it.
type owner struct {
	chat    *Chat
	actual  *conversation.ReadIntent
	binding conversation.Binding
}

// Current maps the once-captured admission guard.
func (o *owner) Current() (port.CurrentTaskAdmission, error) {
	current, err := o.actual.Current()
	if err != nil {
		return nil, err
	}
	guard, err := admission.NewChat(current)
	if err != nil {
		return nil, err
	}
	return guard, nil
}

// Account opens the approval owner scoped to this preview's conversation.
func (o *owner) Account(clock port.IntentClock) (port.IntentAccount, error) {
	scope := accountScope(o.binding)
	approvals, err := conversation.NewAccount(scope, o.chat.gate(), clock)
	if err != nil {
		return nil, err
	}
	return &account{scope: scope, owner: approvals}, nil
}

// Promote stages this exact admission and handle; authorize guards every Send,
// including those that bypass the registry. It waits out another Chat write.
func (o *owner) Promote(ctx context.Context, in port.IntentPromotion, authorize func(context.Context, port.IntentSend) error) (port.IntentTurn, error) {
	input := conversation.Input{
		Binding: o.binding, Prompt: in.Prompt, Selection: selection(in.Selection), Resolution: resolution(in.Resolution),
		Required: conversation.RequiredControls{Model: in.Required.Model, Effort: in.Required.Effort, Mode: in.Required.Mode, Connector: in.Required.Connector},
	}
	guarded := func(ctx context.Context, current *conversation.SendCurrent) error {
		guard, err := admission.NewChatSend(current)
		if err != nil {
			return err
		}
		return authorize(ctx, &send{ChatSend: guard, current: current})
	}
	var h *conversation.Handle
	err := unbusy(ctx, func() (err error) {
		h, err = o.chat.facade.StageReadIntent(ctx, o.actual, input, guarded)
		return err
	})
	if err != nil || h == nil {
		return nil, err
	}
	return &turn{owner: o, live: h, queue: h}, nil
}

// Withdraw closes the never-dispatched admission.
func (o *owner) Withdraw(ctx context.Context) error {
	return o.chat.facade.WithdrawReadIntent(ctx, o.actual)
}

const (
	// cleanupBound bounds the Cancel of an unshown turn, which outlives its caller.
	cleanupBound = 5 * time.Second
	// busyPause and busyBound pace and bound the wait for another Chat write.
	busyPause = 10 * time.Millisecond
	busyBound = 2 * time.Second
)

// unbusy repeats a Chat call for as long as Chat answers that another write holds
// it off. That answer precedes any write or change, so nothing happened; every
// other one is final. Only the waiting is bounded: the call keeps the caller's
// context, because a deadline passing during its own write would fence Chat.
func unbusy(ctx context.Context, call func() error) error {
	bound := time.NewTimer(busyBound)
	defer bound.Stop()
	pause := time.NewTicker(busyPause)
	defer pause.Stop()
	for {
		err := call()
		var failure *conversation.Failure
		if !errors.As(err, &failure) || failure.Code != conversation.BusyCode {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-bound.C:
			return err
		case <-pause.C:
		}
	}
}

// queued is what a staged handle does to the Chat queue.
type queued interface {
	Confirm(context.Context) error
	Retract(context.Context) error
}

// turn is a staged conversation handle. live is registered, queue is the same
// handle as the queue steps see it.
type turn struct {
	owner *owner
	live  *conversation.Handle
	queue queued
}

// Confirm queues the staged turn once no other Chat write holds it off.
func (t *turn) Confirm(ctx context.Context) error {
	return unbusy(ctx, func() error { return t.queue.Confirm(ctx) })
}

// Cancel retracts the queued turn within the cleanup bound.
func (t *turn) Cancel(ctx context.Context) error {
	bounded, stop := context.WithTimeout(ctx, cleanupBound)
	defer stop()
	return unbusy(bounded, func() error { return t.queue.Retract(bounded) })
}

// Retain registers the handle with the check that precedes every Send.
func (t *turn) Retain(id string, beforeSend func(context.Context) error) port.IntentHandle {
	registered, binding := t.owner.chat.retain(id, t.owner.binding, t.live, beforeSend)
	return port.IntentHandle{ID: registered, Binding: portBinding(binding)}
}
