package intent

import (
	"context"
	"errors"
	"time"

	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	admissionpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/admission"
)

// owner is the one captured read admission of the Facade that minted it.
type owner struct {
	chat    *Client
	actual  *conversationpeer.ReadIntent
	binding conversationpeer.Binding
}

// Current maps the once-captured admission guard.
func (o *owner) Current() (peerport.CurrentTaskAdmission, error) {
	current, err := o.actual.Current()
	if err != nil {
		return nil, err
	}
	guard, err := admissionpeer.NewChat(current)
	if err != nil {
		return nil, err
	}
	return guard, nil
}

// Account opens the approval owner scoped to this preview's conversation.
func (o *owner) Account(clock peerport.IntentClock) (peerport.IntentAccount, error) {
	scope := accountScope(o.binding)
	approvals, err := conversationpeer.NewAccount(scope, o.chat.gate(), clock)
	if err != nil {
		return nil, err
	}
	return &account{
		scope: scope,
		owner: approvals,
	}, nil
}

// Promote stages this exact admission and handle; authorize guards every Send,
// including those that bypass the registry. It waits out another Chat write and
// refuses when Chat stays busy.
func (o *owner) Promote(ctx context.Context, params peerport.PromoteParams) (peerport.IntentTurn, error) {
	in := params.Promotion
	authorize := params.Authorize

	input := conversationpeer.Input{
		Binding:    o.binding,
		Prompt:     in.Prompt,
		Selection:  selection(in.Selection),
		Resolution: resolution(in.Resolution),
		Required: conversationpeer.RequiredControls{
			Model:     in.Required.Model,
			Effort:    in.Required.Effort,
			Mode:      in.Required.Mode,
			Connector: in.Required.Connector,
		},
	}
	guarded := func(ctx context.Context, current *conversationpeer.SendCurrent) error {
		guard, err := admissionpeer.NewChatSend(current)
		if err != nil {
			return err
		}
		return authorize(ctx, &send{
			ChatSend: guard,
			current:  current,
		})
	}
	var h *conversationpeer.Handle
	err := unbusy(ctx, func() (err error) {
		h, err = o.chat.facade.StageReadIntent(ctx, o.actual, input, guarded)
		return err
	})
	if busy(err) {
		// Busy precedes any capture, so the preview is as it was.
		return nil, domain.IntentRefusal(conversationpeer.Busy)
	}
	if err != nil || h == nil {
		return nil, err
	}
	return &turn{
		owner: o,
		live:  h,
		queue: h,
	}, nil
}

// Withdraw closes the never-dispatched admission. It does not wait out another
// Chat write, which is refused with nothing begun: the caller holds the reader
// that the write may need.
func (o *owner) Withdraw(ctx context.Context) error {
	err := o.chat.facade.WithdrawReadIntent(ctx, o.actual)
	if busy(err) {
		return domain.IntentRefusal(conversationpeer.Busy)
	}
	return err
}

// busyPause and busyBound pace and bound the wait for another Chat write.
const (
	busyPause = 10 * time.Millisecond
	busyBound = 2 * time.Second
)

// busy reports Chat's answer that work in flight holds a call off.
func busy(err error) bool {
	return errors.Is(err, conversationpeer.Busy)
}

// unbusy repeats a Chat call for as long as Chat answers Busy. That answer
// precedes any write or change, so nothing happened; every other one is final.
// Only the waiting is bounded: the call keeps the caller's context.
func unbusy(ctx context.Context, call func() error) error {
	pause := time.NewTicker(busyPause)
	defer pause.Stop()
	return repeatBusy(ctx, time.Now, pause.C, call)
}

// repeatBusy is unbusy over the clock it is given.
func repeatBusy(ctx context.Context, now func() time.Time, tick <-chan time.Time, call func() error) error {
	deadline := now().Add(busyBound)
	for {
		err := call()
		if !busy(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-tick:
		}
		// Both ends are read right before the repeat: a ready tick starts no late
		// one.
		if ctx.Err() != nil || !now().Before(deadline) {
			return err
		}
	}
}

// queued is what a staged handle does to the Chat queue.
type queued interface {
	Confirm(context.Context, func() bool) error
}

// turn is a staged conversation handle. live is registered, queue is the same
// handle as the queue step sees it.
type turn struct {
	owner *owner
	live  *conversationpeer.Handle
	queue queued
}

// Confirm queues the staged turn once no other Chat write holds it off; check is
// Chat's live callback.
func (t *turn) Confirm(ctx context.Context, check func() bool) error {
	return unbusy(ctx, func() error { return t.queue.Confirm(ctx, check) })
}

// Retain registers the handle with the check that precedes every Send.
func (t *turn) Retain(ctx context.Context, params peerport.RetainParams) (intent.Handle, error) {
	id := params.ID
	beforeSend := params.BeforeSend

	if err := t.owner.chat.retain(ctx, id, t.owner.binding, t.live, beforeSend); err != nil {
		return intent.Handle{}, err
	}
	return intent.Handle{
		ID:      id,
		Binding: portBinding(t.owner.binding),
	}, nil
}
