package dispatch

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// look is the caller's own bound of a look at the page.
const look = 77

func progress(t *testing.T, service *Service, ctx context.Context, handle string) {
	t.Helper()
	if out, err := service.Observe(ctx, ObserveCommand{Handle: handle, DeadlineMillis: look}); err != nil || out == nil {
		t.Fatal(handle, out, err)
	}
}

func (p *page) heard(t *testing.T, want ...string) {
	t.Helper()
	if len(p.said) != len(want) || len(want) > 0 && !reflect.DeepEqual(p.said, want) {
		t.Fatal(p.said, want)
	}
}

func TestTheFirstProgressSendsAndEveryLaterOneLooks(t *testing.T) {
	turns := &page{next: "turn"}
	service := sender(t, turns)
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send turn")
	progress(t, service, ctx, "turn")
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send turn", "look turn", "look turn")
	// A Send has its own bounds, and only the look has the caller's.
	if want := []uint64{1000 + 12_000, 2000 + 12_000, look, look}; !reflect.DeepEqual(turns.deadlines, want) {
		t.Fatal(turns.deadlines)
	}
}

// A request that came too late for a look still sends the turn.
func TestWithoutTimeForALookATurnIsStillSent(t *testing.T) {
	turns := &page{next: "turn"}
	service := sender(t, turns)
	late := ObserveCommand{Handle: "turn"}
	if _, err := service.Observe(ctx, late); err != nil {
		t.Fatal(err)
	}
	if out, err := service.Observe(ctx, late); out != nil || err != ErrNoTime {
		t.Fatal(out, err)
	}
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send turn", "look turn")
	// Where nothing is to be asked, no time is needed.
	turns.at.Released = true
	if _, err := service.Observe(ctx, late); err != nil {
		t.Fatal(err)
	}
}

func TestATurnThatAnotherOperationSentIsOnlyLookedAt(t *testing.T) {
	turns := &page{next: "turn"}
	service := sender(t, turns)
	if out, err := service.Send(ctx, SendCommand{Handle: "turn"}); err != nil || !out.Sent {
		t.Fatal(out, err)
	}
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send turn", "look turn")
}

func TestAProgressDuringTheStepOfTheTurnAsksNothing(t *testing.T) {
	turns := &page{next: "turn"}
	service := sender(t, turns)
	// The first runs while the page is prepared, the second during the Send.
	turns.asking = func() { progress(t, service, ctx, "turn") }
	turns.during = turns.asking
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send turn")
}

// The step of one turn holds up no look at another.
func TestASentTurnIsLookedAtDuringTheSendOfAnother(t *testing.T) {
	turns := &page{next: "one"}
	service := sender(t, turns)
	progress(t, service, ctx, "one")
	turns.next, turns.during = "two", func() { progress(t, service, ctx, "one") }
	progress(t, service, ctx, "two")
	turns.heard(t, "next", "send one", "next", "send two", "look one")
}

func TestAPageThatAnothersProgressReservedIsUsedByTheNext(t *testing.T) {
	turns := &page{queue: []string{"older"}, next: "turn"}
	service := sender(t, turns)
	progress(t, service, ctx, "turn")
	turns.heard(t, "next")
	// The turn has a page and was not sent: this is its Send, not a look.
	progress(t, service, ctx, "older")
	turns.heard(t, "next", "send older")
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send older", "next", "send turn")
}

func TestATurnWithoutAFreePageIsSentByALaterProgress(t *testing.T) {
	turns := &page{full: true}
	service := sender(t, turns)
	progress(t, service, ctx, "turn")
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "next")
	turns.full, turns.next = false, "turn"
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "next", "next", "send turn")
}

// The result says that the message was not sent, so the step is done.
func TestATurnThatEndedUnsentIsDone(t *testing.T) {
	for name, turns := range map[string]*page{
		"without a page": {next: "turn", nextErr: client.ErrNotHandedOut},
		"with a page":    {next: "turn", sendErr: client.ErrNotHandedOut},
	} {
		service := sender(t, turns)
		progress(t, service, ctx, "turn")
		asked := len(turns.said)
		progress(t, service, ctx, "turn")
		if len(turns.said) != asked {
			t.Error(name, turns.said)
		}
	}
}

// Another turn's end is not the wanted one's: that one is sent by its next step.
func TestAnotherTurnThatEndedUnsentLeavesTheTurnQueued(t *testing.T) {
	turns := &page{next: "older", nextErr: client.ErrNotHandedOut}
	service := sender(t, turns)
	progress(t, service, ctx, "turn")
	turns.next, turns.nextErr = "turn", nil
	progress(t, service, ctx, "turn")
	progress(t, service, ctx, "older")
	turns.heard(t, "next", "next", "send turn")
}

func TestAnUnknownSendStaysUnknownAndAsksThePageNothing(t *testing.T) {
	lost := errors.New("lost")
	for name, turns := range map[string]*page{"prepared": {nextErr: lost}, "sent": {next: "turn", sendErr: lost}} {
		service := sender(t, turns)
		var asked int
		for n := range 3 {
			if out, err := service.Observe(ctx, ObserveCommand{Handle: "turn", DeadlineMillis: look}); out != nil || err != lost {
				t.Error(name, out, err)
			}
			if n == 0 {
				asked = len(turns.said)
			}
			// Also once the turn itself says that it is unknown.
			turns.at = client.TurnStanding{Ended: true, Unknown: true}
		}
		if len(turns.said) != asked {
			t.Error(name, turns.said)
		}
	}
}

func TestATurnWithNothingToAskOfAPageAsksNone(t *testing.T) {
	for name, row := range map[string]struct {
		at   client.TurnStanding
		sent bool
	}{
		"held off":            {client.TurnStanding{Busy: true}, false},
		"held off, sent":      {client.TurnStanding{Busy: true}, true},
		"ended":               {client.TurnStanding{Ended: true}, false},
		"ended unsent":        {client.TurnStanding{Ended: true, Unsent: true}, false},
		"ended unsent, asked": {client.TurnStanding{Ended: true, Unsent: true}, true},
		"released":            {client.TurnStanding{Ended: true, Released: true}, true},
		"unknown":             {client.TurnStanding{Unknown: true}, false},
		"unknown, sent":       {client.TurnStanding{Ended: true, Unknown: true}, true},
	} {
		turns := &page{next: "turn"}
		service := sender(t, turns)
		if row.sent {
			progress(t, service, ctx, "turn")
		}
		turns.said, turns.at = nil, row.at
		progress(t, service, ctx, "turn")
		if len(turns.said) != 0 {
			t.Error(name, turns.said)
		}
	}
}

// Its page still has to show that it is quiet, or nothing could follow it.
func TestATurnWithItsResultIsLookedAtUntilItIsReleased(t *testing.T) {
	turns := &page{next: "turn"}
	service := sender(t, turns)
	progress(t, service, ctx, "turn")
	turns.at.Ended = true
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send turn", "look turn")
}

// Nothing was written or asked, so it is no attempt: the turn keeps its page.
func TestASendThatWasHeldOffIsTakenByALaterProgress(t *testing.T) {
	turns := &page{next: "turn", sendErr: client.ErrHeldOff}
	service := sender(t, turns)
	progress(t, service, ctx, "turn")
	if out, err := service.Send(ctx, SendCommand{Handle: "turn"}); err != nil || out.Sent {
		t.Fatal(out, err)
	}
	turns.sendErr = nil
	progress(t, service, ctx, "turn")
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send turn", "send turn", "send turn", "look turn")
}

func TestAProgressPassesOnWhatItCouldNotRead(t *testing.T) {
	lost := errors.New("lost")
	turns := &page{next: "turn", standErr: lost}
	service := sender(t, turns)
	ask := func() error {
		_, err := service.Observe(ctx, ObserveCommand{Handle: "turn", DeadlineMillis: look})
		return err
	}
	if err := ask(); err != lost {
		t.Fatal(err)
	}
	turns.heard(t)
	// Neither failure is one of the Send, so the next step goes on.
	turns.standErr = nil
	progress(t, service, ctx, "turn")
	turns.seeErr = lost
	if err := ask(); err != lost {
		t.Fatal(err)
	}
	turns.seeErr = nil
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send turn", "look turn", "look turn")
}

func TestACallerThatLeavesStopsNoStepAndBeginsNone(t *testing.T) {
	turns := &page{next: "turn"}
	service := sender(t, turns)
	gone, leave := context.WithCancel(ctx)
	leave()
	progress(t, service, gone, "turn")
	turns.heard(t)
	// It leaves while the page is prepared, which stays the turn's.
	gone, leave = context.WithCancel(ctx)
	turns.asking = leave
	progress(t, service, gone, "turn")
	turns.heard(t, "next")
	// It leaves during the Send, which goes on.
	gone, leave = context.WithCancel(ctx)
	kept := &watched{page: turns}
	turns.during, service.parts.Turns = leave, kept
	progress(t, service, gone, "turn")
	if kept.ended != nil || gone.Err() == nil {
		t.Fatal(kept.ended)
	}
	// It leaves while the engine reads where the sent turn stands.
	gone, leave = context.WithCancel(ctx)
	turns.standing = leave
	progress(t, service, gone, "turn")
	turns.standing = nil
	turns.heard(t, "next", "send turn")
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send turn", "look turn")
}

// Neither a page step nor a question about the turn runs under the gate.
func TestNoStepHoldsTheGate(t *testing.T) {
	turns := &page{next: "turn"}
	service := sender(t, turns)
	free := func() { service.parts.Gate.Lock(); service.parts.Gate.Unlock() } //nolint:staticcheck // it only has to be free
	turns.asking, turns.during = free, free
	progress(t, service, ctx, "turn")
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send turn", "look turn")
}
