package turn

import (
	"context"
	"errors"
	"reflect"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

func TestAnObservationThatReadNothingIsNoFailure(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	r.chats.live = live
	handle := r.create(t, "operation").Handle
	for given, want := range map[error]error{
		nil:                        nil,
		capabilityport.ErrBusy:     nil,
		clientport.ErrNotHandedOut: nil,
		errStep:                    errStep,
	} {
		live.err = given
		if err := r.look(ctx, handle, 0); err != want {
			t.Fatal(given, err)
		}
	}
}

// What was read of a page is written, whatever became of the caller.
func TestAnObservationOutlivesItsCaller(t *testing.T) {
	r := newRegistry(t)
	ctx, leave := context.WithCancel(context.Background())
	r.chats.live = &scriptedLive{step: func(ctx context.Context, _ string) {
		leave()
		if ctx.Err() != nil {
			t.Error("the caller cut the observation")
		}
	}}
	if err := r.look(ctx, r.create(t, "operation").Handle, 0); err != nil || ctx.Err() == nil {
		t.Fatal(err)
	}
}

// Work in flight is no failure of the question, and the page is asked for nothing.
func TestTheSendersStepsReadWhereTheTurnStands(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	r.chats.live = live
	handle := r.create(t, "one").Handle
	ask := func() error {
		return r.Observe(ctx, capabilityport.ObserveParams{
			Handle:         handle,
			DeadlineMillis: 10,
		})
	}
	for _, at := range []conversation.State{
		{Phase: "cancelled", HasResult: true, Unsent: true},
		{Phase: "delivered", HasResult: true, Released: true},
		{Phase: "unknown", HasResult: true},
		{Phase: "result-ready", HasResult: true},
	} {
		live.state = at
		if err := ask(); err != nil || live.sent != 0 {
			t.Fatal(at, err, live.sent)
		}
	}
	live.err = capabilityport.ErrBusy
	if err := ask(); err != nil || live.sent != 0 {
		t.Fatal(err, live.sent)
	}
	live.err = errStep
	if err := ask(); err != errStep {
		t.Fatal(err)
	}
	if err := r.Observe(ctx, capabilityport.ObserveParams{
		Handle:         "absent",
		DeadlineMillis: 0,
	}); err != capabilityport.ErrHandleRefused {
		t.Fatal(err)
	}
}

func TestTheSendersLookNamesTheTurnAndPassesItsFailureOn(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	looks := 0
	live := &scriptedLive{step: func(_ context.Context, call string) {
		if call == "observe" {
			looks++
		}
	}}
	r.chats.live = live
	handle := r.create(t, "one").Handle
	if err := r.look(ctx, "absent", 10); err != capabilityport.ErrHandleRefused || looks != 0 {
		t.Fatal(err, looks)
	}
	if err := r.look(ctx, handle, 10); err != nil || looks != 1 {
		t.Fatal(err, looks)
	}
	live.err = errStep
	if err := r.look(ctx, handle, 10); err != errStep {
		t.Fatal(err)
	}
}

// lookBound is the caller's own bound of a look at the page.
const lookBound = 77

func progress(t *testing.T, service *Capability, ctx context.Context, handle string) {
	t.Helper()
	if err := service.Observe(ctx, capabilityport.ObserveParams{
		Handle:         handle,
		DeadlineMillis: lookBound,
	}); err != nil {
		t.Fatal(handle, err)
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
	if want := []uint64{1000 + 12_000, 2000 + 12_000, lookBound, lookBound}; !reflect.DeepEqual(turns.deadlines, want) {
		t.Fatal(turns.deadlines)
	}
}

// A request that came too late for a look still sends the turn.
func TestWithoutTimeForALookATurnIsStillSent(t *testing.T) {
	turns := &page{next: "turn"}
	service := sender(t, turns)
	late := func() error {
		return service.Observe(ctx, capabilityport.ObserveParams{
			Handle:         "turn",
			DeadlineMillis: 0,
		})
	}
	if err := late(); err != nil {
		t.Fatal(err)
	}
	if err := late(); err != capabilityport.ErrNoTime {
		t.Fatal(err)
	}
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send turn", "look turn")
	// Where nothing is to be asked, no time is needed.
	turns.at.Released = true
	if err := late(); err != nil {
		t.Fatal(err)
	}
}

func TestATurnThatAnotherOperationSentIsOnlyLookedAt(t *testing.T) {
	turns := &page{next: "turn"}
	service := sender(t, turns)
	if sent, err := service.Send(ctx, "turn"); err != nil || !sent {
		t.Fatal(sent, err)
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
	turns := &page{
		queue: []string{"older"},
		next:  "turn",
	}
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
		"without a page": {next: "turn", nextErr: clientport.ErrNotHandedOut},
		"with a page":    {next: "turn", sendErr: clientport.ErrNotHandedOut},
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
	turns := &page{
		next:    "older",
		nextErr: clientport.ErrNotHandedOut,
	}
	service := sender(t, turns)
	progress(t, service, ctx, "turn")
	turns.next, turns.nextErr = "turn", nil
	progress(t, service, ctx, "turn")
	progress(t, service, ctx, "older")
	turns.heard(t, "next", "next", "send turn")
}

func TestAnUnknownSendStaysUnknownAndAsksThePageNothing(t *testing.T) {
	lost := errors.New("lost")
	for name, turns := range map[string]*page{
		"prepared": {nextErr: lost},
		"sent":     {next: "turn", sendErr: lost},
	} {
		service := sender(t, turns)
		var asked int
		for n := range 3 {
			if err := service.Observe(ctx, capabilityport.ObserveParams{
				Handle:         "turn",
				DeadlineMillis: lookBound,
			}); err != lost {
				t.Error(name, err)
			}
			if n == 0 {
				asked = len(turns.said)
			}
			// Also once the turn itself says that it is unknown.
			turns.at = standing{
				Ended:   true,
				Unknown: true,
			}
		}
		if len(turns.said) != asked {
			t.Error(name, turns.said)
		}
	}
}

func TestATurnWithNothingToAskOfAPageAsksNone(t *testing.T) {
	for name, row := range map[string]struct {
		at   standing
		sent bool
	}{
		"held off":       {standing{Busy: true}, false},
		"held off, sent": {standing{Busy: true}, true},
		"ended":          {standing{Ended: true}, false},
		"ended unsent": {standing{
			Ended:  true,
			Unsent: true,
		}, false},
		"ended unsent, asked": {standing{
			Ended:  true,
			Unsent: true,
		}, true},
		"released": {standing{
			Ended:    true,
			Released: true,
		}, true},
		"unknown": {standing{Unknown: true}, false},
		"unknown, sent": {standing{
			Ended:   true,
			Unknown: true,
		}, true},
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
	turns := &page{
		next:    "turn",
		sendErr: capabilityport.ErrBusy,
	}
	service := sender(t, turns)
	progress(t, service, ctx, "turn")
	if sent, err := service.Send(ctx, "turn"); err != nil || sent {
		t.Fatal(sent, err)
	}
	turns.sendErr = nil
	progress(t, service, ctx, "turn")
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send turn", "send turn", "send turn", "look turn")
}

func TestAProgressPassesOnWhatItCouldNotRead(t *testing.T) {
	lost := errors.New("lost")
	turns := &page{
		next:     "turn",
		standErr: lost,
	}
	service := sender(t, turns)
	ask := func() error {
		return service.Observe(ctx, capabilityport.ObserveParams{
			Handle:         "turn",
			DeadlineMillis: lookBound,
		})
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
	turns.during = leave
	progress(t, service, gone, "turn")
	if turns.ended != nil || gone.Err() == nil {
		t.Fatal(turns.ended)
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
	free := func() {
		for _, gate := range []owner.Gate{service.parts.Pages, service.parts.Gate} {
			gate.Lock()
			gate.Unlock() //nolint:staticcheck // it only has to be free
		}
	}
	turns.asking, turns.during = free, free
	progress(t, service, ctx, "turn")
	progress(t, service, ctx, "turn")
	turns.heard(t, "next", "send turn", "look turn")
}
