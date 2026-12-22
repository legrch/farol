package intent

import (
	"context"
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
// including those that bypass the registry.
func (o *owner) Promote(ctx context.Context, in port.IntentPromotion, authorize func(context.Context, port.IntentSend) error) (port.IntentTurn, error) {
	h, err := o.chat.facade.StageReadIntent(ctx, o.actual, conversation.Input{
		Binding: o.binding, Prompt: in.Prompt, Selection: selection(in.Selection), Resolution: resolution(in.Resolution),
		Required: conversation.RequiredControls{Model: in.Required.Model, Effort: in.Required.Effort, Mode: in.Required.Mode, Connector: in.Required.Connector},
	}, func(ctx context.Context, current *conversation.SendCurrent) error {
		guard, err := admission.NewChatSend(current)
		if err != nil {
			return err
		}
		return authorize(ctx, &send{ChatSend: guard, current: current})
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

// cleanupBound bounds the Cancel of an unshown turn, which outlives its caller.
const cleanupBound = 5 * time.Second

// queued is what a staged handle does to the Chat queue.
type queued interface {
	Confirm(context.Context) error
	Cancel(context.Context) error
}

// turn is a staged conversation handle. live is registered, queue is the same
// handle as the queue steps see it.
type turn struct {
	owner *owner
	live  *conversation.Handle
	queue queued
}

// Confirm queues the staged turn.
func (t *turn) Confirm(ctx context.Context) error { return t.queue.Confirm(ctx) }

// Cancel withdraws the queued turn within the cleanup bound.
func (t *turn) Cancel(ctx context.Context) error {
	bounded, stop := context.WithTimeout(ctx, cleanupBound)
	defer stop()
	return t.queue.Cancel(bounded)
}

// Retain registers the handle with the check that precedes every Send.
func (t *turn) Retain(id string, beforeSend func(context.Context) error) port.IntentHandle {
	registered, binding := t.owner.chat.retain(id, t.owner.binding, t.live, beforeSend)
	return port.IntentHandle{ID: registered, Binding: portBinding(binding)}
}
