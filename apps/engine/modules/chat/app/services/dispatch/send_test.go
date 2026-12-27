package dispatch

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

var ctx = context.Background()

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
		if out, err := service.Send(ctx, SendCommand{Handle: "turn"}); out != nil || !errors.Is(err, ErrCrossed) {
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
	kept := &watched{page: turns}
	service.parts.Turns = kept
	if sent, err := service.Send(ctx, SendCommand{Handle: "one"}); err != nil || !sent.Sent || kept.ended != nil {
		t.Fatal(sent, err, kept.ended)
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

// watched records whether the context of a Send had ended when it returned.
type watched struct {
	*page
	ended error
}

func (w *watched) Send(ctx context.Context, handle string, deadline uint64) error {
	err := w.page.Send(ctx, handle, deadline)
	w.ended = ctx.Err()
	return err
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
