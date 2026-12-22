package intent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/modules/computer/app/port"
)

func TestPromoteSendsTheExactInputAndRetainsTheReturnedHandle(t *testing.T) {
	ctx := context.Background()
	facade := &facadeDouble{}
	var retained *conversation.Handle
	var checked func(context.Context) error
	chat := New(nil, func(id string, b conversation.Binding, live *conversation.Handle, before func(context.Context) error) (string, conversation.Binding) {
		retained, checked = live, before
		return id, b
	}, gate)
	chat.facade = facade
	owner, err := chat.Admit(ctx, binding, "digest")
	if err != nil {
		t.Fatal(err)
	}
	selected := port.IntentSelection{Provider: "provider", Alias: "alias", AccountID: "account", ModelID: "model", Effort: "effort", Mode: "mode", ToolsEnabled: true, ConnectorID: "connector", ConnectorGrantID: "grant"}
	resolved := selected
	resolved.Alias = "resolved"
	in := port.IntentPromotion{Prompt: "prompt", Selection: selected,
		Resolution: port.IntentResolution{RequestedAlias: "a", RequestedExecutor: "x", RequestedEffort: "e", RequestedMode: "m", Resolved: resolved, ConfigSHA256: "sha", TranslationID: "t"},
		Required:   port.IntentControls{Model: true, Mode: true}}
	authorized := 0
	turn, err := owner.Promote(ctx, in, func(context.Context, port.IntentSend) error { authorized++; return nil })
	if err != nil || facade.promoted != facade.owner {
		t.Fatal(err)
	}
	want := conversation.Input{Binding: chatForm, Prompt: "prompt",
		Selection:  conversation.Selection{Provider: "provider", Alias: "alias", AccountID: "account", ModelID: "model", Effort: "effort", Mode: "mode", ToolsEnabled: true, ConnectorID: "connector", ConnectorGrantID: "grant"},
		Resolution: conversation.ModelResolution{RequestedAlias: "a", RequestedExecutor: "x", RequestedEffort: "e", RequestedMode: "m", Resolved: conversation.Selection{Provider: "provider", Alias: "resolved", AccountID: "account", ModelID: "model", Effort: "effort", Mode: "mode", ToolsEnabled: true, ConnectorID: "connector", ConnectorGrantID: "grant"}, ConfigSHA256: "sha", TranslationID: "t"},
		Required:   conversation.RequiredControls{Model: true, Mode: true}}
	if facade.input != want {
		t.Fatalf("%+v", facade.input)
	}
	// A Send without a live capability never reaches the authorization.
	if err := facade.authorize(ctx, nil); err == nil || authorized != 0 {
		t.Fatal(err, authorized)
	}
	if err := facade.authorize(ctx, &conversation.SendCurrent{}); err != nil || authorized != 1 {
		t.Fatal(err, authorized)
	}
	before := func(context.Context) error { return errors.New("checked") }
	handle := turn.Retain("handle", before)
	if handle != (port.IntentHandle{ID: "handle", Binding: binding}) || retained != facade.handle || checked(ctx).Error() != "checked" {
		t.Fatal(handle)
	}
}

func TestPromoteAndWithdrawKeepTheFacadeRefusal(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("chat")
	facade := &facadeDouble{}
	chat := New(nil, nil, gate)
	chat.facade = facade
	owner, err := chat.Admit(ctx, binding, "digest")
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []bool{false, true} {
		facade.promote, facade.absent = failure, absent
		if absent {
			facade.promote = nil
		}
		if turn, err := owner.Promote(ctx, port.IntentPromotion{}, nil); turn != nil || err != facade.promote {
			t.Fatal(turn, err)
		}
	}
	facade.withdraw = failure
	if err := owner.Withdraw(ctx); err != failure {
		t.Fatal(err)
	}
}

// queueDouble is a labelled double of a staged handle's queue steps.
type queueDouble struct {
	confirm, cancel error
	confirmed       context.Context
	cancelled       context.Context
	open            bool
	// busy refuses that many calls as held off by another write.
	busy, calls int
}

var held = &conversation.Failure{Code: conversation.BusyCode}

func (q *queueDouble) answer(err error) error {
	q.calls++
	if q.busy > 0 {
		q.busy--
		return held
	}
	return err
}
func (q *queueDouble) Confirm(ctx context.Context) error {
	q.confirmed = ctx
	return q.answer(q.confirm)
}
func (q *queueDouble) Retract(ctx context.Context) error {
	q.cancelled, q.open = ctx, ctx.Err() == nil
	return q.answer(q.cancel)
}

func TestPromotedTurnQueuesOnTheCallerAndCancelsWithinABound(t *testing.T) {
	ctx := context.Background()
	facade := &facadeDouble{}
	chat := New(nil, nil, gate)
	chat.facade = facade
	owner, err := chat.Admit(ctx, binding, "digest")
	if err != nil {
		t.Fatal(err)
	}
	promoted, err := owner.Promote(ctx, port.IntentPromotion{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	staged := promoted.(*turn)
	// The queue steps are those of the very handle that is registered.
	if staged.live != facade.handle || staged.queue != queued(facade.handle) {
		t.Fatal("another handle would be queued")
	}
	queue := &queueDouble{confirm: errors.New("confirm"), cancel: errors.New("cancel")}
	staged.queue = queue
	caller, stop := context.WithCancel(ctx)
	defer stop()
	if err := promoted.Confirm(caller); err != queue.confirm || queue.confirmed != caller {
		t.Fatal(err)
	}
	before := time.Now()
	if err := promoted.Cancel(ctx); err != queue.cancel || !queue.open {
		t.Fatal(err)
	}
	deadline, bounded := queue.cancelled.Deadline()
	if !bounded || deadline.Before(before) || deadline.After(time.Now().Add(cleanupBound)) || queue.cancelled.Err() == nil {
		t.Fatal("unbounded or unreleased cleanup", deadline, bounded)
	}
}

// Only the exact Busy answer says that nothing happened, so only it is repeated:
// on each of the three Chat steps, and never past an answer that is final.
func TestPromotionWaitsOutOnlyABusyChat(t *testing.T) {
	ctx := context.Background()
	promote := func(refusals ...error) (port.IntentTurn, *facadeDouble, error) {
		facade := &facadeDouble{held: refusals}
		chat := New(nil, nil, gate)
		chat.facade = facade
		owner, err := chat.Admit(ctx, binding, "digest")
		if err != nil {
			t.Fatal(err)
		}
		turn, err := owner.Promote(ctx, port.IntentPromotion{}, nil)
		return turn, facade, err
	}
	promoted, facade, err := promote(held, held)
	if err != nil || promoted == nil || facade.stages != 3 {
		t.Fatal("stage not repeated", err, facade.stages)
	}
	staged := promoted.(*turn)
	for name, step := range map[string]func(context.Context) error{"confirm": promoted.Confirm, "cancel": promoted.Cancel} {
		queue := &queueDouble{busy: 2}
		staged.queue = queue
		if err := step(ctx); err != nil || queue.calls != 3 {
			t.Fatal(name, "not repeated", err, queue.calls)
		}
	}
	for _, final := range []error{
		&conversation.Failure{Code: "CHAT_LIFECYCLE_UNSETTLED"},
		&conversation.Failure{Code: "CHAT_LIFECYCLE_CANCELLED"},
		&conversation.Failure{Code: "CHAT_TRANSITION"},
		errors.New(conversation.BusyCode),
	} {
		if got, facade, err := promote(final); got != nil || err != final || facade.stages != 1 {
			t.Fatal("stage repeated", final, err, facade.stages)
		}
		queue := &queueDouble{confirm: final, cancel: final}
		staged.queue = queue
		if err := promoted.Confirm(ctx); err != final || queue.calls != 1 {
			t.Fatal("confirm repeated", final, err, queue.calls)
		}
		if err := promoted.Cancel(ctx); err != final || queue.calls != 2 {
			t.Fatal("cancel repeated", final, err, queue.calls)
		}
	}
}

func TestPromotionStopsWaitingForABusyChat(t *testing.T) {
	ended, stop := context.WithCancel(context.Background())
	defer stop()
	calls := 0
	if err := unbusy(ended, func() error {
		if calls++; calls == 2 {
			stop()
		}
		return held
	}); err != held || calls > 3 {
		t.Fatal("waited past its caller", err, calls)
	}
	// A write that never finishes: the wait ends on its own, without spinning.
	calls = 0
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
