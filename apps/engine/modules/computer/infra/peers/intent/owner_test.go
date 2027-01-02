package intent

import (
	"context"
	"errors"
	"testing"
	"time"

	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

func TestPromoteSendsTheExactInputAndRetainsTheReturnedHandle(t *testing.T) {
	ctx := context.Background()
	facade := &facadeDouble{}
	var retained *conversationpeer.Handle
	var checked func(context.Context) error
	chat := New(nil, func(_ context.Context, _ string, _ conversationpeer.Binding, live *conversationpeer.Handle, before func(context.Context) error) error {
		retained, checked = live, before
		return nil
	}, gate)
	chat.facade = facade
	owner, err := chat.Admit(ctx, peerport.AdmitParams{
		Binding: binding,
		Digest:  "digest",
	})
	if err != nil {
		t.Fatal(err)
	}
	selected := intent.Selection{
		Provider:         "provider",
		Alias:            "alias",
		AccountID:        "account",
		ModelID:          "model",
		Effort:           "effort",
		Mode:             "mode",
		ToolsEnabled:     true,
		ConnectorID:      "connector",
		ConnectorGrantID: "grant",
	}
	resolved := selected
	resolved.Alias = "resolved"
	in := intent.Promotion{
		Prompt:    "prompt",
		Selection: selected,
		Resolution: intent.Resolution{
			RequestedAlias:    "a",
			RequestedExecutor: "x",
			RequestedEffort:   "e",
			RequestedMode:     "m",
			Resolved:          resolved,
			ConfigSHA256:      "sha",
			TranslationID:     "t",
		},
		Required: intent.Controls{
			Model: true,
			Mode:  true,
		},
	}
	authorized := 0
	turn, err := owner.Promote(ctx, peerport.PromoteParams{
		Promotion: in,
		Authorize: func(context.Context, peerport.IntentSend) error { authorized++; return nil },
	})
	if err != nil || facade.promoted != facade.owner {
		t.Fatal(err)
	}
	want := conversationpeer.Input{
		Binding: chatForm,
		Prompt:  "prompt",
		Selection: conversationpeer.Selection{
			Provider:         "provider",
			Alias:            "alias",
			AccountID:        "account",
			ModelID:          "model",
			Effort:           "effort",
			Mode:             "mode",
			ToolsEnabled:     true,
			ConnectorID:      "connector",
			ConnectorGrantID: "grant",
		},
		Resolution: conversationpeer.ModelResolution{
			RequestedAlias:    "a",
			RequestedExecutor: "x",
			RequestedEffort:   "e",
			RequestedMode:     "m",
			Resolved: conversationpeer.Selection{
				Provider:         "provider",
				Alias:            "resolved",
				AccountID:        "account",
				ModelID:          "model",
				Effort:           "effort",
				Mode:             "mode",
				ToolsEnabled:     true,
				ConnectorID:      "connector",
				ConnectorGrantID: "grant",
			},
			ConfigSHA256:  "sha",
			TranslationID: "t",
		},
		Required: conversationpeer.RequiredControls{
			Model: true,
			Mode:  true,
		},
	}
	if facade.input != want {
		t.Fatalf("%+v", facade.input)
	}
	// A Send without a live capability never reaches the authorization.
	if err := facade.authorize(ctx, nil); err == nil || authorized != 0 {
		t.Fatal(err, authorized)
	}
	if err := facade.authorize(ctx, &conversationpeer.SendCurrent{}); err != nil || authorized != 1 {
		t.Fatal(err, authorized)
	}
	before := func(context.Context) error { return errors.New("checked") }
	handle, err := turn.Retain(ctx, peerport.RetainParams{
		ID:         "handle",
		BeforeSend: before,
	})
	if err != nil || handle != (intent.Handle{
		ID:      "handle",
		Binding: binding,
	}) || retained != facade.handle || checked(ctx).Error() != "checked" {
		t.Fatal(handle)
	}
}

func TestPromoteAndWithdrawKeepTheFacadeRefusal(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("chat")
	facade := &facadeDouble{}
	chat := New(nil, nil, gate)
	chat.facade = facade
	owner, err := chat.Admit(ctx, peerport.AdmitParams{
		Binding: binding,
		Digest:  "digest",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []bool{false, true} {
		facade.promote, facade.absent = failure, absent
		if absent {
			facade.promote = nil
		}
		if turn, err := owner.Promote(ctx, peerport.PromoteParams{
			Promotion: intent.Promotion{},
			Authorize: nil,
		}); turn != nil || err != facade.promote {
			t.Fatal(turn, err)
		}
	}
	facade.withdraw = failure
	if err := owner.Withdraw(ctx); err != failure {
		t.Fatal(err)
	}
	facade.withdraw = held
	if err := owner.Withdraw(ctx); err != domain.IntentRefusal(conversationpeer.Busy) {
		t.Fatal(err)
	}
}

// queueDouble is a labelled double of a staged handle's queue step.
type queueDouble struct {
	confirm   error
	confirmed context.Context
	answers   []bool
	// busy refuses that many calls as held off by another write.
	busy  int
	calls int
}

var held = conversationpeer.Busy

func (q *queueDouble) Confirm(ctx context.Context, live func() bool) error {
	q.confirmed = ctx
	q.calls++
	if q.busy > 0 {
		q.busy--
		return held
	}
	if q.confirm != nil {
		return q.confirm
	}
	q.answers = append(q.answers, live())
	return nil
}

// promoteOver stages one preview over a facade that refuses with refusals first.
func promoteOver(ctx context.Context, t *testing.T, refusals ...error) (peerport.IntentTurn, *facadeDouble, error) {
	t.Helper()
	facade := &facadeDouble{held: refusals}
	chat := New(nil, nil, gate)
	chat.facade = facade
	owner, err := chat.Admit(ctx, peerport.AdmitParams{
		Binding: binding,
		Digest:  "digest",
	})
	if err != nil {
		t.Fatal(err)
	}
	turn, err := owner.Promote(ctx, peerport.PromoteParams{
		Promotion: intent.Promotion{},
		Authorize: nil,
	})
	return turn, facade, err
}

func TestPromotedTurnQueuesTheRegisteredHandleOnTheCaller(t *testing.T) {
	ctx := context.Background()
	promoted, facade, err := promoteOver(ctx, t)
	if err != nil {
		t.Fatal(err)
	}
	staged := promoted.(*turn)
	// The queue step is that of the very handle that is registered.
	if staged.live != facade.handle || staged.queue != queued(facade.handle) {
		t.Fatal("another handle would be queued")
	}
	queue := &queueDouble{}
	staged.queue = queue
	caller, stop := context.WithCancel(ctx)
	defer stop()
	if err := promoted.Confirm(caller, func() bool { return true }); err != nil || queue.confirmed != caller || len(queue.answers) != 1 || !queue.answers[0] {
		t.Fatal(err, queue.answers)
	}
}

// Only the exact Busy answer says that nothing happened, so only it is repeated,
// on both Chat steps, and never past an answer that is final.
func TestPromotionWaitsOutOnlyABusyChat(t *testing.T) {
	ctx := context.Background()
	promoted, facade, err := promoteOver(ctx, t, held, held)
	if err != nil || promoted == nil || facade.stages != 3 {
		t.Fatal("stage not repeated", err, facade.stages)
	}
	staged := promoted.(*turn)
	queue := &queueDouble{busy: 2}
	staged.queue = queue
	if err := promoted.Confirm(ctx, func() bool { return true }); err != nil || queue.calls != 3 || len(queue.answers) != 1 {
		t.Fatal("confirm not repeated", err, queue.calls)
	}
	for _, final := range []error{
		conversationpeer.Failure("CHAT_LIFECYCLE_UNSETTLED"),
		conversationpeer.Failure("CHAT_LIFECYCLE_CANCELLED"),
		conversationpeer.Failure("CHAT_TRANSITION"),
		errors.New(string(conversationpeer.Busy)),
	} {
		if got, facade, err := promoteOver(ctx, t, final); got != nil || err != final || facade.stages != 1 {
			t.Fatal("stage repeated", final, err, facade.stages)
		}
		queue := &queueDouble{confirm: final}
		staged.queue = queue
		if err := promoted.Confirm(ctx, func() bool { return true }); err != final || queue.calls != 1 {
			t.Fatal("confirm repeated", final, err, queue.calls)
		}
	}
}

// A stage still held off when the wait ends captured nothing, and says so as a
// known refusal. A held off Confirm stays the error it is.
func TestPromotionRefusesAStageThatStayedBusy(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	facade := &facadeDouble{held: []error{held}}
	chat := New(nil, nil, gate)
	chat.facade = facade
	owner, err := chat.Admit(ctx, peerport.AdmitParams{
		Binding: binding,
		Digest:  "digest",
	})
	if err != nil {
		t.Fatal(err)
	}
	stop()
	got, err := owner.Promote(ctx, peerport.PromoteParams{
		Promotion: intent.Promotion{},
		Authorize: nil,
	})
	if got != nil || err != domain.IntentRefusal(conversationpeer.Busy) || facade.stages != 1 {
		t.Fatal(got, err, facade.stages)
	}
	staged := &turn{queue: &queueDouble{busy: 1}}
	if err := staged.Confirm(ctx, func() bool { return true }); err != held {
		t.Fatal(err)
	}
}

// Both ends of the wait are read right before each repeat, so a tick that is
// already due starts no late call.
func TestPromotionStartsNoRepeatPastItsEnd(t *testing.T) {
	due := make(chan time.Time)
	close(due)
	for name, end := range map[string]func(now *time.Time, stop context.CancelFunc){
		"bound":  func(now *time.Time, _ context.CancelFunc) { *now = now.Add(busyBound) },
		"caller": func(_ *time.Time, stop context.CancelFunc) { stop() },
	} {
		for range 50 {
			ctx, stop := context.WithCancel(context.Background())
			now, calls := time.Unix(1, 0), 0
			err := repeatBusy(ctx, func() time.Time { return now }, due, func() error {
				if calls++; calls > 1 {
					return errors.New("late repeat")
				}
				end(&now, stop)
				return held
			})
			stop()
			if err != held || calls != 1 {
				t.Fatal(name, err, calls)
			}
		}
	}
	// Just short of the bound the call is still repeated.
	now, calls := time.Unix(1, 0), 0
	if err := repeatBusy(context.Background(), func() time.Time { return now }, due, func() error {
		if calls++; calls == 1 {
			now = now.Add(busyBound - time.Nanosecond)
			return held
		}
		return nil
	}); err != nil || calls != 2 {
		t.Fatal(err, calls)
	}
}

// A write that never finishes: the real wait ends on its own, without spinning.
func TestPromotionStopsWaitingForABusyChat(t *testing.T) {
	calls := 0
	began, done := time.Now(), make(chan error, 1)
	go func() { done <- unbusy(context.Background(), func() error { calls++; return held }) }()
	select {
	case err := <-done:
		if waited := time.Since(began); err != held || waited < busyBound || calls > int(busyBound/busyPause)+2 {
			t.Fatal("wrong bound", err, waited, calls)
		}
	case <-time.After(5 * busyBound):
		t.Fatal("unbounded wait")
	}
}
