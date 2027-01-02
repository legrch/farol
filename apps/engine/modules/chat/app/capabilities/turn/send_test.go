package turn

import (
	"context"
	"errors"
	"reflect"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

var ctx = context.Background()

func TestTheRetainedCheckRunsBeforeEverySend(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	checks := 0
	var refuse error
	check := func(ctx context.Context) error {
		if err := r.sendPage(ctx, "live", 0); err != capabilityport.ErrBusy {
			t.Fatal("second guard entered", err)
		}
		if checks++; live.sent != checks-1 {
			t.Error("the message went before its check")
		}
		return refuse
	}
	if err := r.Retain(RetainParams{
		Handle:     "live",
		Binding:    turn.TurnBinding{},
		Live:       live,
		BeforeSend: check,
	}); err != nil {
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
	if err := r.Retain(RetainParams{
		Handle:     "live",
		Binding:    binding,
		Live:       kept,
		BeforeSend: nil,
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.sendPage(ctx, "live", 0); err != nil || kept.sent != 1 {
		t.Fatal(err, kept.sent)
	}
	check := func(context.Context) error { checks++; return nil }
	if err := r.Retain(RetainParams{
		Handle:     "live",
		Binding:    binding,
		Live:       replacement,
		BeforeSend: check,
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.sendPage(ctx, "live", 0); err != nil || kept.sent != 1 || replacement.sent != 1 || checks != 1 {
		t.Fatal(err, kept.sent, replacement.sent, checks)
	}

	// A replacement can win during the guard, even with the same live pointer.
	replace := func(context.Context) error {
		return r.Retain(RetainParams{
			Handle:     "live",
			Binding:    binding,
			Live:       replacement,
			BeforeSend: check,
		})
	}
	if err := r.Retain(RetainParams{
		Handle:     "live",
		Binding:    binding,
		Live:       replacement,
		BeforeSend: replace,
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.sendPage(ctx, "live", 0); err != capabilityport.ErrHandleRefused || replacement.sent != 1 || checks != 1 {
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
		if err := r.Retain(RetainParams{
			Handle:     handle,
			Binding:    admitted.Binding,
			Live:       scriptedAdmission(admitted.Binding),
			BeforeSend: nil,
		}); err != capabilityport.ErrHandleRefused {
			t.Fatal("released a turn while its send was blocked", err)
		}
		if err := r.sendPage(ctx, handle, 0); err != capabilityport.ErrBusy {
			t.Fatal("concurrent send", err)
		}
	}
	for _, want := range []error{clientport.ErrNotHandedOut, capabilityport.ErrBusy, errStep} {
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
	if err := r.sendPage(ctx, "absent", 10); !errors.Is(err, capabilityport.ErrHandleRefused) || live.sent != 0 {
		t.Fatal(err, live.sent)
	}
	// A Send that was held off leaves the turn with its page, to be sent later.
	live.err = capabilityport.ErrBusy
	if sent, err := r.Send(ctx, admitted.Handle); err != nil || sent || live.sent != 1 {
		t.Fatal(sent, err, live.sent)
	}
	live.err = nil
	r.chats.prepared = nil
	if sent, err := r.Send(ctx, admitted.Handle); err != nil || !sent || live.sent != 2 {
		t.Fatal(sent, err, live.sent)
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
	r.chats.prepareErr = clientport.ErrNotHandedOut
	if handle, full, err := r.next(ctx, 10); !errors.Is(err, clientport.ErrNotHandedOut) || full || handle != second.Handle {
		t.Fatal(handle, full, err)
	}
}

func TestNextWithoutATurnIsFullOrUnknown(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	for _, waits := range []error{capabilityport.ErrFull, capabilityport.ErrBusy} {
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
		sent, err := service.Send(ctx, "turn")
		if err != nil || !sent {
			t.Fatal(sent, err)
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
	if sent, err := service.Send(ctx, "turn"); err != nil || sent {
		t.Fatal(sent, err)
	}
	turns.full, turns.next = false, "turn"
	if sent, err := service.Send(ctx, "turn"); err != nil || !sent {
		t.Fatal(sent, err)
	}
	if !reflect.DeepEqual(turns.said, []string{"next", "next", "send turn"}) {
		t.Fatal(turns.said)
	}
}

// The page goes to the oldest turn, whichever is asked for.
func TestATurnKeepsThePageItGotWhileAnotherWasWanted(t *testing.T) {
	turns := &page{
		queue: []string{"older"},
		next:  "turn",
	}
	service := sender(t, turns)
	// One command asks for one page: the wanted turn stays queued.
	if sent, err := service.Send(ctx, "turn"); err != nil || sent {
		t.Fatal(sent, err)
	}
	if !reflect.DeepEqual(turns.said, []string{"next"}) {
		t.Fatal(turns.said)
	}
	for _, handle := range []string{"turn", "older"} {
		if sent, err := service.Send(ctx, handle); err != nil || !sent {
			t.Fatal(handle, sent, err)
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
		"the page was not answered": {&page{nextErr: lost}, lost, []string{"next"}},
		"the message was not answered of": {&page{
			next:    "turn",
			sendErr: lost,
		}, lost, []string{"next", "send turn"}},
	} {
		service := sender(t, row.turns)
		for range 2 {
			if sent, err := service.Send(ctx, "turn"); sent || !errors.Is(err, row.want) {
				t.Error(name, sent, err)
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
	if sent, err := service.Send(ctx, "turn"); err != nil || sent {
		t.Fatal(sent, err)
	}
	for range 2 {
		if sent, err := service.Send(ctx, "turn"); sent || !errors.Is(err, errCrossed) {
			t.Fatal(sent, err)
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
			if sent, err := service.Send(ctx, handle); err != nil || sent {
				t.Error(handle, sent, err)
			}
		}
	}
	if sent, err := service.Send(ctx, "turn"); err != nil || !sent {
		t.Fatal(sent, err)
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
	if sent, err := service.Send(ctx, "one"); err != nil || !sent || turns.ended != nil || ctx.Err() == nil {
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
		if sent, err := service.Send(ctx, "one"); err != nil || sent {
			t.Fatal(sent, err)
		}
	}
	if !reflect.DeepEqual(turns.said, []string{"next"}) {
		t.Fatal(turns.said)
	}
	turns.asking = nil
	if sent, err := service.Send(context.Background(), "one"); err != nil || !sent {
		t.Fatal(sent, err)
	}
	if !reflect.DeepEqual(turns.said, []string{"next", "send one"}) {
		t.Fatal(turns.said)
	}
}

// The refusal is the ended turn's own, whichever was asked for.
func TestATurnThatWasNotHandedOutIsRefusedAloneAndOnce(t *testing.T) {
	turns := &page{
		next:    "older",
		nextErr: clientport.ErrNotHandedOut,
	}
	service := sender(t, turns)
	if sent, err := service.Send(ctx, "turn"); err != nil || sent {
		t.Fatal("another turn's refusal ended the wanted one", sent, err)
	}
	turns.next, turns.nextErr = "turn", nil
	if sent, err := service.Send(ctx, "turn"); err != nil || !sent {
		t.Fatal(sent, err)
	}
	for range 2 {
		if sent, err := service.Send(ctx, "older"); sent || !errors.Is(err, clientport.ErrNotHandedOut) {
			t.Fatal(sent, err)
		}
	}
	if !reflect.DeepEqual(turns.said, []string{"next", "next", "send turn"}) {
		t.Fatal(turns.said)
	}
}

// A turn that may have been sent is not answered as queued.
func TestAFailureIsAnsweredDuringTheStepOfAnotherTurn(t *testing.T) {
	lost := errors.New("lost")
	turns := &page{
		next:    "first",
		sendErr: lost,
	}
	service := sender(t, turns)
	if _, err := service.Send(ctx, "first"); err != lost {
		t.Fatal(err)
	}
	asked := 0
	turns.next, turns.sendErr = "second", nil
	turns.asking = func() {
		asked++
		if sent, err := service.Send(ctx, "first"); sent || err != lost {
			t.Error(sent, err)
		}
	}
	if sent, err := service.Send(ctx, "second"); err != nil || !sent || asked == 0 {
		t.Fatal(sent, err, asked)
	}
	if !reflect.DeepEqual(turns.said, []string{"next", "send first", "next", "send second"}) {
		t.Fatal(turns.said)
	}
}

// The read-only operation is given the owner itself as its sender.
func TestTheSenderPortSendsTheRetainedTurn(t *testing.T) {
	turns := &page{next: "turn"}
	var port capabilityport.Sender = sender(t, turns)
	if sent, err := port.Send(ctx, "turn"); err != nil || !sent || !reflect.DeepEqual(turns.said, []string{"next", "send turn"}) {
		t.Fatal(sent, err, turns.said)
	}
}
