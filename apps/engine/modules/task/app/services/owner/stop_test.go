package owner

import (
	"bytes"
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestTheOwnerStopsATurnWithTheConnectorSwitchedOff(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		id := e.created("op")
		if restarted {
			e = e.restart()
		}
		o := e.switchedOff().owner(&handofffixture.OwnerWay{E: e.Engine})
		if _, err := e.connector().StopHandoff(context.Background(), stopping(id, "op", "theirs")); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal("the connector was not switched off", err)
		}
		for range 2 {
			out, err := o.StopHandoff(context.Background(), pressing(id, "stop"))
			if err != nil || !out.Requested || out.Ended || !out.Receipt.CancelRequested || e.Codex.Sent() != 2 {
				t.Fatal(restarted, out, err)
			}
		}
		if _, err := o.StopHandoff(context.Background(), StopHandoffCommand{
			DeadlineMillis: deadline(),
			OperationID:    "other",
			TaskID:         id,
			DispatchID:     "stale",
		}); !errors.Is(err, domain.ErrDispatch) || e.Codex.Sent() != 2 {
			t.Fatal("stale dispatch", err)
		}
		e.Codex.End("op", task.Interrupted, "")
		if out, err := o.StopHandoff(context.Background(), pressing(id, "stop")); err != nil || !out.Ended || e.Codex.Sent() != 2 {
			t.Fatal(out, err)
		}
	}
}

// The folder moved or its branch has a name Farol does not follow: the live route
// stands and does not pass. The turn is stopped all the same, once, and nothing
// else is sent over the way that did it.
func TestTheOwnerStopsATurnWhoseLiveRouteDoesNotPass(t *testing.T) {
	for _, refusal := range []error{domain.ErrIdentity, domain.ErrState, domain.ErrUnavailable, domain.ErrUnknown} {
		e := start(t)
		id := e.created("op")
		way := &handofffixture.OwnerWay{E: e.Engine}
		o := e.owner(way)
		e.Recheck = refusal
		if out, err := o.StopHandoff(context.Background(), pressing(id, "none")); out != nil || err == nil || e.Codex.Sent() != 1 {
			t.Fatal(refusal, "stopped without a way", out, err)
		}
		way.StopsOnly()
		for range 2 {
			out, err := o.StopHandoff(context.Background(), pressing(id, "stop"))
			if err != nil || !out.Requested || !out.Receipt.CancelRequested || e.Codex.Sent() != 2 || way.Reduced == 0 {
				t.Fatal(refusal, out, err, e.Codex.Sent())
			}
		}
		if out, err := o.StopHandoff(context.Background(), StopHandoffCommand{
			DeadlineMillis: deadline(),
			OperationID:    "other",
			TaskID:         id,
			DispatchID:     "stale",
		}); out != nil || !errors.Is(err, domain.ErrDispatch) || e.Codex.Sent() != 2 {
			t.Fatal(refusal, "stale dispatch", out, err)
		}
	}
}

// contested lets another call take the operation between the first claim and the next.
type contested struct {
	capabilityport.Profile
	claims int
}

func (c *contested) Claim(input capabilityport.ClaimParams) (func(), error) {
	operationID, caller := input.OperationID, input.Caller

	if c.claims++; c.claims == 2 {
		if _, err := c.Profile.Claim(capabilityport.ClaimParams{
			OperationID: operationID,
			Caller:      caller,
		}); err != nil {
			return nil, err
		}
	}
	return c.Profile.Claim(capabilityport.ClaimParams{
		OperationID: operationID,
		Caller:      caller,
	})
}

// Two calls carry one press. The other one may be sending the stop, so this one does
// not say that nothing was sent.
func TestAnOwnersStopTakenByAnotherCallBetweenItsWaysIsHeld(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Recheck = domain.ErrIdentity
	lifetime := &contested{Profile: e.Served.Profile}
	e.Served.Profile = lifetime
	o := e.owner((&handofffixture.OwnerWay{E: e.Engine}).StopsOnly())
	out, err := o.StopHandoff(context.Background(), pressing(id, "stop"))
	if out != nil || !errors.Is(err, capabilityport.ErrHandoffHeld) || lifetime.claims != 2 || e.Codex.Sent() != 1 {
		t.Fatal(out, err, lifetime.claims)
	}
}

// A live route that passes is the way, and the other one is not asked for.
func TestTheOwnersStopTakesTheLiveRouteWhileItPasses(t *testing.T) {
	e := start(t)
	id := e.created("op")
	way := (&handofffixture.OwnerWay{E: e.Engine}).StopsOnly()
	if out, err := e.owner(way).StopHandoff(context.Background(), pressing(id, "stop")); err != nil || !out.Receipt.CancelRequested || way.Reduced != 0 {
		t.Fatal(out, err, way.Reduced)
	}
}

func TestAnOwnersStopWithoutAWayStoresNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	o := e.switchedOff().owner(&handofffixture.OwnerWay{
		E:    e.Engine,
		Gone: true,
	})
	stored := e.Bytes()
	out, err := o.StopHandoff(context.Background(), pressing(id, "stop"))
	if out != nil || !errors.Is(err, domain.ErrUnavailable) || errors.Is(err, domain.ErrUnknown) || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
		t.Fatal(out, err)
	}
}

// A stop that is stored may have been sent: without a way it is not told as
// refused, and it is never sent again.
func TestAnOwnersStoredStopIsNeverToldAsRefusedNorSentAgain(t *testing.T) {
	e := start(t)
	id := e.created("op")
	way := &handofffixture.OwnerWay{E: e.Engine}
	o := e.owner(way)
	e.Codex.Lost = "turn"
	out, err := o.StopHandoff(context.Background(), pressing(id, "stop"))
	if err != nil || out.Receipt.State != task.Uncertain || out.Ended || e.Codex.Sent() != 2 {
		t.Fatal(out, err)
	}
	e.Codex.Lost = ""
	if out, err := o.StopHandoff(context.Background(), pressing(id, "stop")); err != nil || out.Receipt.State != task.Uncertain || e.Codex.Sent() != 2 {
		t.Fatal("asked twice", out, err)
	}
	way.Gone = true
	if out, err := o.StopHandoff(context.Background(), pressing(id, "stop")); out != nil || !errors.Is(err, domain.ErrUnknown) || e.Codex.Sent() != 2 {
		t.Fatal(out, err)
	}
}

func TestAnOwnersStopKeepsTheProofsOfTheService(t *testing.T) {
	e := start(t)
	id := e.created("op")
	o := e.owner(&handofffixture.OwnerWay{E: e.Engine})
	for name, c := range map[string]struct {
		command StopHandoffCommand
		want    error
	}{
		"no operation": {StopHandoffCommand{
			DeadlineMillis: deadline(),
			TaskID:         id,
			DispatchID:     "op",
		}, domain.ErrInvalid},
		"no such task":    {pressing("t-000000000000000000000000", "stop"), domain.ErrNotFound},
		"another's press": {pressing(id, "op"), domain.ErrConflict},
	} {
		if out, err := o.StopHandoff(context.Background(), c.command); out != nil || !errors.Is(err, c.want) || e.Codex.Sent() != 1 {
			t.Fatal(name, out, err)
		}
	}
	e.Grant.Capabilities.Cancel = false
	if out, err := o.StopHandoff(context.Background(), pressing(id, "stop")); out != nil || !errors.Is(err, domain.ErrUnsupported) || e.Codex.Sent() != 1 {
		t.Fatal("a stop without the proof of an interrupt", out, err)
	}
}

// reachedAfterRestart is an owner of a run that remembers no way, and finds one
// once it looks.
func reachedAfterRestart(t *testing.T) (*engine, string, *handofffixture.OwnerWay) {
	t.Helper()
	e := start(t)
	id := e.created("op")
	e = e.restart()
	way := (&handofffixture.OwnerWay{
		E:         e.Engine,
		Reachable: true,
	}).StopsOnly()
	way.Gone = true
	e.switchedOff()
	return e, id, way
}

func TestAnOwnersStopAfterARestartSendsOneInterruptToTheStoredTurn(t *testing.T) {
	e, id, way := reachedAfterRestart(t)
	out, err := e.owner(way).StopHandoff(context.Background(), pressing(id, "press"))
	if err != nil || !out.Requested || out.Receipt.State != task.Known || !out.Receipt.CancelRequested || e.Codex.Sent() != 2 {
		t.Fatal(out, err)
	}
	sent := e.Codex.Dispatched[1]
	if sent.Action != task.Cancel || sent.OperationID != "press" || sent.Expected.ThreadID != "thread-"+id || sent.Expected.TurnID != "turn-op" {
		t.Fatal(sent)
	}
}

func TestAnOwnersReachedStopWithALostAnswerIsUnknownAndNeverSentAgain(t *testing.T) {
	e, id, way := reachedAfterRestart(t)
	o := e.owner(way)
	e.Codex.Lost = "turn"
	out, err := o.StopHandoff(context.Background(), pressing(id, "press"))
	if err != nil || out.Receipt.State != task.Uncertain || e.Codex.Sent() != 2 {
		t.Fatal(out, err)
	}
	e.Codex.Lost = ""
	if out, err := o.StopHandoff(context.Background(), pressing(id, "press")); err != nil || out.Receipt.State != task.Uncertain || e.Codex.Sent() != 2 {
		t.Fatal("asked twice", out, err)
	}
}

func TestAnOwnersStopAfterARestartOfATurnThatEndedSendsNothing(t *testing.T) {
	e, id, way := reachedAfterRestart(t)
	e.Codex.End("op", task.Completed, "")
	out, err := e.owner(way).StopHandoff(context.Background(), pressing(id, "press"))
	if err != nil || out.Receipt.State != task.Rejected || out.Receipt.CancelRequested || e.Codex.Sent() != 1 {
		t.Fatal(out, err)
	}
}

// Without a Codex nothing is stored, the press looks once, and the next one may
// try again.
func TestAnOwnersStopThatFindsNoCodexStoresNothingAndMayBePressedAgain(t *testing.T) {
	e, id, way := reachedAfterRestart(t)
	o := e.owner(way)
	only := way.Only
	way.Only = nil
	stored := e.Bytes()
	out, err := o.StopHandoff(context.Background(), pressing(id, "press"))
	if out != nil || !errors.Is(err, domain.ErrUnavailable) || errors.Is(err, domain.ErrUnknown) || way.Sought != 1 || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
		t.Fatal(out, err, way.Sought)
	}
	way.Only = only
	if out, err := o.StopHandoff(context.Background(), pressing(id, "press")); err != nil || !out.Receipt.CancelRequested || e.Codex.Sent() != 2 {
		t.Fatal(out, err)
	}
}

// The ask that may look for Codex is made before the stop takes its turn at the
// turnstile.
func TestAnOwnersStopLooksForCodexOutsideTheTurnstile(t *testing.T) {
	e, id, way := reachedAfterRestart(t)
	lifetime := &counted{Profile: e.Served.Profile}
	e.Served.Profile = lifetime
	held := []int{}
	o := e.owner(&watched{
		OwnerWay: way,
		ask:      func() { held = append(held, lifetime.inside) },
	})
	if _, err := o.StopHandoff(context.Background(), pressing(id, "press")); err != nil || len(held) == 0 || held[0] != 0 || lifetime.taken == 0 {
		t.Fatal(held, err, lifetime.taken)
	}
}

// counted is a lifetime that says whether a call is inside its turnstile.
type counted struct {
	capabilityport.Profile
	inside int
	taken  int
}

func (c *counted) Hold(ctx context.Context) (func(), error) {
	release, err := c.Profile.Hold(ctx)
	if err != nil {
		return nil, err
	}
	c.inside++
	c.taken++
	return func() { c.inside--; release() }, nil
}

// watched calls ask before each look for Codex.
type watched struct {
	*handofffixture.OwnerWay
	ask func()
}

func (w *watched) Stopping(ctx context.Context, binding task.Binding) (*capabilityport.HandoffGrant, error) {
	w.ask()
	return w.OwnerWay.Stopping(ctx, binding)
}

// lapsing is the way that only stops whose grant the test can make stale, as when
// what it was read from is evicted or replaced.
type lapsing struct {
	*handofffixture.OwnerWay
	asked []int
	held  *int
	stale bool
}

func (w *lapsing) Stopping(ctx context.Context, binding task.Binding) (*capabilityport.HandoffGrant, error) {
	w.asked = append(w.asked, *w.held)
	if w.stale {
		return nil, domain.ErrUnavailable
	}
	grant, err := w.OwnerWay.Stopping(ctx, binding)
	if grant != nil {
		grant.Authority = lapsed{handofffixture.Proofless{Bound: binding}, &w.stale}
	}
	return grant, err
}

type lapsed struct {
	handofffixture.Proofless
	stale *bool
}

func (l lapsed) Recheck(ctx context.Context, binding task.Binding) error {
	if *l.stale {
		return domain.ErrIdentity
	}
	return l.Proofless.Recheck(ctx, binding)
}

// admitting runs admit as the stop takes its turn at the turnstile.
type admitting struct {
	*counted
	admit func()
}

func (a admitting) Hold(ctx context.Context) (func(), error) {
	a.admit()
	return a.counted.Hold(ctx)
}

// What was asked before the turnstile is all that a press asks: a grant that went
// stale meanwhile is refused by its own authority and Codex is not looked for again.
func TestAnOwnersStopWhoseGrantWentStaleLooksForNothingBehindTheTurnstile(t *testing.T) {
	e, id, way := reachedAfterRestart(t)
	lifetime := &counted{Profile: e.Served.Profile}
	stale := &lapsing{
		OwnerWay: way,
		held:     &lifetime.inside,
	}
	e.Served.Profile = admitting{lifetime, func() { stale.stale = len(stale.asked) > 0 }}
	stored := e.Bytes()
	out, err := e.owner(stale).StopHandoff(context.Background(), pressing(id, "press"))
	if out != nil || err == nil || errors.Is(err, domain.ErrUnknown) || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
		t.Fatal(out, err)
	}
	if !stale.stale || len(stale.asked) != 1 || stale.asked[0] != 0 {
		t.Fatal("asked again", stale.stale, stale.asked)
	}
}

func TestOwnerListsAndStopsEachClientsTaskAfterRestart(t *testing.T) {
	for _, client := range []task.Client{task.ChatGPT, task.ClaudeLocal} {
		t.Run(string(client), func(t *testing.T) {
			e := start(t)
			out, err := e.slotFor(client).CreateHandoff(t.Context(), creating("op"))
			if err != nil {
				t.Fatal(err)
			}
			e = e.restart()
			o := e.switchedOff().owner(&handofffixture.OwnerWay{E: e.Engine})
			rows, err := rowsOf(t.Context(), o)
			if err != nil || len(rows) != 1 || rows[0].TaskID != out.TaskID {
				t.Fatal(rows, err)
			}
			if got, err := o.StopHandoff(t.Context(), pressing(out.TaskID, "stop")); err != nil || !got.Requested {
				t.Fatal(got, err)
			}
			op, err := e.Store.FindOperation(t.Context(), "stop")
			if err != nil || op == nil || !client.Owns(op.Intent.Admission) {
				t.Fatal("owner changed the task client", op, err)
			}
		})
	}
}
