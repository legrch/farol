package conversation_test

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
)

// promote stages and confirms as a consumer with no check of its own left.
func promote(ctx context.Context, f *conversation.Facade, r *conversation.ReadIntent, i conversation.Input) (*conversation.Handle, error) {
	h, err := f.StageReadIntent(ctx, r, i, func(ctx context.Context, current *conversation.SendCurrent) error {
		return current.WithCurrent(ctx, func(*conversation.Binding) error { return nil })
	})
	if err != nil {
		return nil, err
	}
	if err := h.Confirm(ctx, func() bool { return true }); err != nil {
		return nil, err
	}
	return h, nil
}

func TestReadIntentFacadeCapturesCurrentThroughPromotionAndFollow(t *testing.T) {
	f, service, turns, b, i := sharedTurns(t)
	ctx := context.Background()
	r, err := f.AdmitReadIntent(ctx, i.Binding, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	current, err := r.Current()
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.Current()
	if err != nil || again != current {
		t.Fatal("Current was reconstructed", err)
	}
	inspect := func(got *admission.TaskBinding) error {
		want := admission.TaskBinding{OwnerID: i.Binding.OwnerID, SessionID: i.Binding.SessionID, TaskID: i.Binding.TaskID, TaskEpoch: i.Binding.TaskEpoch, ParticipantID: i.Binding.ParticipantID, TurnID: i.Binding.TurnID}
		if got == nil || *got != want {
			t.Fatal("captured binding changed", got)
		}
		return nil
	}
	if err := current.WithCurrent(ctx, inspect); err != nil {
		t.Fatal(err)
	}
	h, err := promote(ctx, f, r, i)
	if err != nil {
		t.Fatal(err)
	}
	if err := current.WithCurrent(ctx, inspect); err != nil {
		t.Fatal(err)
	}
	if _, err := promote(ctx, f, r, i); err != nil || b.sends != 0 {
		t.Fatal("duplicate promotion", err)
	}
	mustRetain(t, turns, "handle", i.Binding, h, nil)
	if next, err := service.Next(ctx, turn.NextCommand{DeadlineMillis: 100}); err != nil || next.Handle != "handle" {
		t.Fatal(next, err)
	}
	if _, err := service.Send(ctx, turn.SendCommand{Handle: "handle", DeadlineMillis: 100}); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 3; n++ {
		observeTurn(t, service)
	}
	read, err := service.Read(ctx, turn.ReadQuery{Handle: "handle"})
	if err != nil || !read.Result.Complete || read.Result.Binding != toRetainBinding(i.Binding) || read.Result.Text != "<answer>\nline two" {
		t.Fatal(read, err)
	}
	if err := current.WithCurrent(ctx, func(got *admission.TaskBinding) error {
		if got != nil {
			t.Fatal("terminal result still grants admission")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Acknowledge(ctx, turn.AcknowledgeCommand{Handle: "handle", ResultID: read.Result.ResultID}); err != nil {
		t.Fatal(err)
	}
	observeTurn(t, service)
	previous := "handle"
	follow, err := service.Create(ctx, turn.CreateCommand{OperationID: "next-operation", SessionID: i.Binding.SessionID, Previous: &previous, Prompt: "fixture follow-up", Required: domainselection.RequiredControls{Model: true, Effort: true}, Selection: domainselection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "cheap", Effort: "low"}})
	if err != nil || follow == nil {
		t.Fatal("promoted turn cannot be followed", err)
	}
	if b.sends != 1 {
		t.Fatal("read/replay/follow redispatched")
	}
}

func TestReadIntentFacadeWithdrawalClosesCapturedCurrent(t *testing.T) {
	f, b, i := fixture(t)
	r, err := f.AdmitReadIntent(context.Background(), i.Binding, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	current, err := r.Current()
	if err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if err := f.WithdrawReadIntent(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	if err := current.WithCurrent(context.Background(), func(got *admission.TaskBinding) error {
		if got != nil {
			t.Fatal("withdrawn read still current")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if h, err := promote(context.Background(), f, r, i); h != nil || err == nil || b.sends != 0 {
		t.Fatal("withdrawn admission promoted", err)
	}
}

func TestReadIntentFacadeRejectsOpaqueZeroForeignAndCrossedInput(t *testing.T) {
	f, b, i := fixture(t)
	r, err := f.AdmitReadIntent(context.Background(), i.Binding, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	other, _, _ := fixture(t)
	for _, opaque := range []*conversation.ReadIntent{nil, {}, r} {
		owner := f
		if opaque == r {
			owner = other
		}
		if h, err := promote(context.Background(), owner, opaque, i); h != nil || err == nil {
			t.Fatal("foreign/zero intent promoted", err)
		}
		if err := owner.WithdrawReadIntent(context.Background(), opaque); err == nil {
			t.Fatal("foreign/zero intent withdrawn")
		}
	}
	var zero conversation.ReadIntent
	if c, err := zero.Current(); c != nil || err == nil {
		t.Fatal("zero Current", err)
	}
	crossed := i
	crossed.Binding.TaskEpoch++
	if h, err := promote(context.Background(), f, r, crossed); h != nil || err == nil {
		t.Fatal("crossed binding promoted", err)
	}
	if _, err := promote(context.Background(), f, r, i); err != nil {
		t.Fatal(err)
	}
	crossed = i
	crossed.Prompt += " changed"
	if h, err := promote(context.Background(), f, r, crossed); h != nil || err == nil {
		t.Fatal("new prompt accepted", err)
	}
	if err := f.WithdrawReadIntent(context.Background(), r); err == nil || b.sends != 0 {
		t.Fatal("promoted handle withdrawn", err)
	}
}
