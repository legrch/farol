package turn

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

var ctx = context.Background()

func TestTheRetainedCheckRunsBeforeEverySend(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	checks := 0
	var refuse error
	check := func(ctx context.Context) error {
		if err := r.sendPage(ctx, "live", 0); err != capability.ErrBusy {
			t.Fatal("second guard entered", err)
		}
		if checks++; live.sent != checks-1 {
			t.Error("the message went before its check")
		}
		return refuse
	}
	if err := r.views.Retain("live", turn.TurnBinding{}, live, check); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 2; n++ {
		if err := r.sendPage(ctx, "live", 0); err != nil || checks != n || live.sent != n {
			t.Fatal(err, checks, live.sent)
		}
	}
	refuse = errStep
	if err := r.sendPage(ctx, "live", 0); err != errStep || checks != 3 || live.sent != 2 {
		t.Fatal(err, checks, live.sent)
	}
}

// A turn retained again is sent with the check and to the conversation of the
// later registration, and one that is replaced while its check runs is not sent.
func TestAKeptTurnNeverSendsItsReplacement(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	var checks int
	binding := turn.TurnBinding{TurnID: "same"}
	kept, replacement := scriptedAdmission(binding), scriptedAdmission(binding)
	if err := r.views.Retain("live", binding, kept, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.sendPage(ctx, "live", 0); err != nil || kept.sent != 1 {
		t.Fatal(err, kept.sent)
	}
	check := func(context.Context) error { checks++; return nil }
	if err := r.views.Retain("live", binding, replacement, check); err != nil {
		t.Fatal(err)
	}
	if err := r.sendPage(ctx, "live", 0); err != nil || kept.sent != 1 || replacement.sent != 1 || checks != 1 {
		t.Fatal(err, kept.sent, replacement.sent, checks)
	}

	// A replacement can win during the guard, even with the same live pointer.
	replace := func(context.Context) error {
		return r.views.Retain("live", binding, replacement, check)
	}
	if err := r.views.Retain("live", binding, replacement, replace); err != nil {
		t.Fatal(err)
	}
	if err := r.sendPage(ctx, "live", 0); err != ErrHandleRefused || replacement.sent != 1 || checks != 1 {
		t.Fatal(err, replacement.sent, checks)
	}
}

func TestSendReturnsTheFailureAsItIs(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	r.chats.live = live
	admitted := r.create(t, "operation")
	handle := admitted.Handle
	live.step = func(ctx context.Context, _ string) {
		r.free(t, "send")
		if err := r.views.Retain(handle, admitted.Binding, scriptedAdmission(admitted.Binding), nil); err != ErrHandleRefused {
			t.Fatal("released a turn while its send was blocked", err)
		}
		if err := r.sendPage(ctx, handle, 0); err != capability.ErrBusy {
			t.Fatal("concurrent send", err)
		}
	}
	for _, want := range []error{client.ErrNotHandedOut, capability.ErrBusy, errStep} {
		live.err = want
		if err := r.sendPage(ctx, handle, 0); err != want {
			t.Fatal(want, err)
		}
	}
}

// The sender of queued turns takes its two steps by the turn's own name.
func TestTheSendersStepsNameTheTurn(t *testing.T) {
	r := newRegistry(t)
	ctx := context.Background()
	admitted := r.create(t, "one")
	r.chats.prepared = &admitted.Binding
	if handle, full, err := r.next(ctx, 10); err != nil || full || handle != admitted.Handle {
		t.Fatal(handle, full, err)
	}
	live := r.chats.live.(*scriptedLive)
	if err := r.sendPage(ctx, "absent", 10); !errors.Is(err, ErrHandleRefused) || live.sent != 0 {
		t.Fatal(err, live.sent)
	}
	// A Send that was held off leaves the turn with its page, to be sent later.
	live.err = capability.ErrBusy
	if out, err := r.Send(ctx, SendCommand{Handle: admitted.Handle}); err != nil || out.Sent || live.sent != 1 {
		t.Fatal(out, err, live.sent)
	}
	live.err = nil
	r.chats.prepared = nil
	if out, err := r.Send(ctx, SendCommand{Handle: admitted.Handle}); err != nil || !out.Sent || live.sent != 2 {
		t.Fatal(out, err, live.sent)
	}
}

func TestNextNamesTheTurnOfThePage(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	r.create(t, "first")
	second := r.create(t, "second")
	r.chats.prepared = &second.Binding
	if handle, full, err := r.next(ctx, 10); err != nil || full || handle != second.Handle {
		t.Fatal(handle, full, err)
	}
	// The turn that no browser was given has ended, and is named beside the error.
	r.chats.prepareErr = client.ErrNotHandedOut
	if handle, full, err := r.next(ctx, 10); !errors.Is(err, client.ErrNotHandedOut) || full || handle != second.Handle {
		t.Fatal(handle, full, err)
	}
}

func TestNextWithoutATurnIsFullOrUnknown(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	for _, waits := range []error{capability.ErrFull, capability.ErrBusy} {
		r.chats.prepareErr = waits
		if handle, full, err := r.next(ctx, 10); err != nil || !full || handle != "" {
			t.Fatal(waits, handle, full, err)
		}
	}
	r.chats.prepareErr = errStep
	if handle, full, err := r.next(ctx, 10); handle != "" || full || err != errStep {
		t.Fatal(handle, full, err)
	}
	r.chats.prepareErr = nil
	for _, prepared := range []*turn.TurnBinding{nil, {TurnID: "nobody's"}} {
		r.chats.prepared = prepared
		if handle, full, err := r.next(ctx, 10); handle != "" || full || err != errPreparedOwnerUnknown {
			t.Fatal(handle, full, err)
		}
	}
}

func TestATurnGetsItsPageAndIsSentOnce(t *testing.T) {
	turns := &page{next: "turn"}
	service := sender(t, turns)
	for range 3 {
		out, err := service.Send(ctx, SendCommand{Handle: "turn"})
		if err != nil || !out.Sent {
			t.Fatal(out, err)
		}
	}
	if !reflect.DeepEqual(turns.said, []string{"next", "send turn"}) {
		t.Fatal(turns.said)
	}
	// Each step has the whole of its own time.
	if !reflect.DeepEqual(turns.deadlines, []uint64{1000 + 12_000, 2000 + 12_000}) {
		t.Fatal(turns.deadlines)
	}
}

func TestATurnWithoutAFreePageStaysQueued(t *testing.T) {
	turns := &page{full: true}
	service := sender(t, turns)
	if out, err := service.Send(ctx, SendCommand{Handle: "turn"}); err != nil || out.Sent {
		t.Fatal(out, err)
	}
	turns.full, turns.next = false, "turn"
	if out, err := service.Send(ctx, SendCommand{Handle: "turn"}); err != nil || !out.Sent {
		t.Fatal(out, err)
	}
	if !reflect.DeepEqual(turns.said, []string{"next", "next", "send turn"}) {
		t.Fatal(turns.said)
	}
}

// The page goes to the oldest turn, whichever is asked for.
func TestATurnKeepsThePageItGotWhileAnotherWasWanted(t *testing.T) {
	turns := &page{queue: []string{"older"}, next: "turn"}
	service := sender(t, turns)
	// One command asks for one page: the wanted turn stays queued.
	if out, err := service.Send(ctx, SendCommand{Handle: "turn"}); err != nil || out.Sent {
		t.Fatal(out, err)
	}
	if !reflect.DeepEqual(turns.said, []string{"next"}) {
		t.Fatal(turns.said)
	}
	for _, handle := range []string{"turn", "older"} {
		if out, err := service.Send(ctx, SendCommand{Handle: handle}); err != nil || !out.Sent {
			t.Fatal(handle, out, err)
		}
	}
	if !reflect.DeepEqual(turns.said, []string{"next", "next", "send turn", "send older"}) {
		t.Fatal(turns.said)
	}
}

func TestWhatMayHaveBeenSentIsNotAskedForAgain(t *testing.T) {
	lost := errors.New("lost")
	for name, row := range map[string]struct {
		turns *page
		want  error
		said  []string
	}{
		"the page was not answered":       {&page{nextErr: lost}, lost, []string{"next"}},
		"the message was not answered of": {&page{next: "turn", sendErr: lost}, lost, []string{"next", "send turn"}},
	} {
		service := sender(t, row.turns)
		for range 2 {
			if out, err := service.Send(ctx, SendCommand{Handle: "turn"}); out != nil || !errors.Is(err, row.want) {
				t.Error(name, out, err)
			}
		}
		if !reflect.DeepEqual(row.turns.said, row.said) {
			t.Error(name, row.turns.said)
		}
	}
}

func TestATurnThatIsGivenASecondPageStopsTheSend(t *testing.T) {
	turns := &page{next: "other"}
	service := sender(t, turns)
	if out, err := service.Send(ctx, SendCommand{Handle: "turn"}); err != nil || out.Sent {
		t.Fatal(out, err)
	}
	for range 2 {
		if out, err := service.Send(ctx, SendCommand{Handle: "turn"}); out != nil || !errors.Is(err, errCrossed) {
			t.Fatal(out, err)
		}
	}
	if !reflect.DeepEqual(turns.said, []string{"next", "next"}) {
		t.Fatal(turns.said)
	}
}

// A question that arrives during a page step waits for nothing and asks the page
// nothing: the pipe that carries it also carries the page's answer.
func TestAQuestionDuringAStepIsAnsweredAtOnce(t *testing.T) {
	turns := &page{next: "turn"}
	service := sender(t, turns)
	turns.during = func() {
		for _, handle := range []string{"turn", "other"} {
			if out, err := service.Send(ctx, SendCommand{Handle: handle}); err != nil || out.Sent {
				t.Error(handle, out, err)
			}
		}
	}
	if out, err := service.Send(ctx, SendCommand{Handle: "turn"}); err != nil || !out.Sent {
		t.Fatal(out, err)
	}
	if len(turns.said) != 2 {
		t.Fatal(turns.said)
	}
}

// The end of the caller's pipe does not stop a step that was begun: what came of
// the Send is written under its context.
func TestABegunSendOutlivesItsCaller(t *testing.T) {
	turns := &page{next: "one"}
	service := sender(t, turns)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	turns.during = cancel
	if sent, err := service.Send(ctx, SendCommand{Handle: "one"}); err != nil || !sent.Sent || turns.ended != nil || ctx.Err() == nil {
		t.Fatal(sent, err, turns.ended)
	}
}

// No further step begins for a caller that is gone. A page that was prepared for
// it is written and stays the turn's: a later Send uses it, and no other.
func TestNoStepBeginsForACallerThatIsGone(t *testing.T) {
	turns := &page{next: "one"}
	service := sender(t, turns)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	turns.asking = cancel
	for range 2 {
		if sent, err := service.Send(ctx, SendCommand{Handle: "one"}); err != nil || sent.Sent {
			t.Fatal(sent, err)
		}
	}
	if !reflect.DeepEqual(turns.said, []string{"next"}) {
		t.Fatal(turns.said)
	}
	turns.asking = nil
	if sent, err := service.Send(context.Background(), SendCommand{Handle: "one"}); err != nil || !sent.Sent {
		t.Fatal(sent, err)
	}
	if !reflect.DeepEqual(turns.said, []string{"next", "send one"}) {
		t.Fatal(turns.said)
	}
}

// The refusal is the ended turn's own, whichever was asked for.
func TestATurnThatWasNotHandedOutIsRefusedAloneAndOnce(t *testing.T) {
	turns := &page{next: "older", nextErr: client.ErrNotHandedOut}
	service := sender(t, turns)
	if out, err := service.Send(ctx, SendCommand{Handle: "turn"}); err != nil || out.Sent {
		t.Fatal("another turn's refusal ended the wanted one", out, err)
	}
	turns.next, turns.nextErr = "turn", nil
	if out, err := service.Send(ctx, SendCommand{Handle: "turn"}); err != nil || !out.Sent {
		t.Fatal(out, err)
	}
	for range 2 {
		if out, err := service.Send(ctx, SendCommand{Handle: "older"}); out != nil || !errors.Is(err, client.ErrNotHandedOut) {
			t.Fatal(out, err)
		}
	}
	if !reflect.DeepEqual(turns.said, []string{"next", "next", "send turn"}) {
		t.Fatal(turns.said)
	}
}

// A turn that may have been sent is not answered as queued.
func TestAFailureIsAnsweredDuringTheStepOfAnotherTurn(t *testing.T) {
	lost := errors.New("lost")
	turns := &page{next: "first", sendErr: lost}
	service := sender(t, turns)
	if _, err := service.Send(ctx, SendCommand{Handle: "first"}); err != lost {
		t.Fatal(err)
	}
	asked := 0
	turns.next, turns.sendErr = "second", nil
	turns.asking = func() {
		asked++
		if out, err := service.Send(ctx, SendCommand{Handle: "first"}); out != nil || err != lost {
			t.Error(out, err)
		}
	}
	if out, err := service.Send(ctx, SendCommand{Handle: "second"}); err != nil || !out.Sent || asked == 0 {
		t.Fatal(out, err, asked)
	}
	if !reflect.DeepEqual(turns.said, []string{"next", "send first", "next", "send second"}) {
		t.Fatal(turns.said)
	}
}
