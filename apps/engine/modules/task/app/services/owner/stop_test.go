package owner

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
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
		if _, err := e.connector().Stop(context.Background(), stopping(id, "op", "theirs")); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal("the connector was not switched off", err)
		}
		for range 2 {
			out, err := o.Stop(context.Background(), pressing(id, "stop"))
			if err != nil || !out.Requested || out.Ended || !out.Receipt.CancelRequested || e.Codex.Sent() != 2 {
				t.Fatal(restarted, out, err)
			}
		}
		if _, err := o.Stop(context.Background(), StopCommand{DeadlineMillis: deadline(), OperationID: "other", TaskID: id, DispatchID: "stale"}); !errors.Is(err, task.ErrDispatch) || e.Codex.Sent() != 2 {
			t.Fatal("stale dispatch", err)
		}
		e.Codex.End("op", task.Interrupted, "")
		if out, err := o.Stop(context.Background(), pressing(id, "stop")); err != nil || !out.Ended || e.Codex.Sent() != 2 {
			t.Fatal(out, err)
		}
	}
}

// The folder moved or its branch has a name Farol does not follow: the live route
// stands and does not pass. The turn is stopped all the same, once, and nothing
// else is sent over the way that did it.
func TestTheOwnerStopsATurnWhoseLiveRouteDoesNotPass(t *testing.T) {
	for _, refusal := range []error{task.ErrIdentity, task.ErrState, task.ErrUnavailable, task.ErrUnknown} {
		e := start(t)
		id := e.created("op")
		way := &handofffixture.OwnerWay{E: e.Engine}
		o := e.owner(way)
		e.Recheck = refusal
		if out, err := o.Stop(context.Background(), pressing(id, "none")); out != nil || err == nil || e.Codex.Sent() != 1 {
			t.Fatal(refusal, "stopped without a way", out, err)
		}
		way.StopsOnly()
		for range 2 {
			out, err := o.Stop(context.Background(), pressing(id, "stop"))
			if err != nil || !out.Requested || !out.Receipt.CancelRequested || e.Codex.Sent() != 2 || way.Reduced == 0 {
				t.Fatal(refusal, out, err, e.Codex.Sent())
			}
		}
		if out, err := o.Stop(context.Background(), StopCommand{DeadlineMillis: deadline(), OperationID: "other", TaskID: id, DispatchID: "stale"}); out != nil || !errors.Is(err, task.ErrDispatch) || e.Codex.Sent() != 2 {
			t.Fatal(refusal, "stale dispatch", out, err)
		}
	}
}

// contested lets another call take the operation between the first claim and the next.
type contested struct {
	capability.HandoffLifetime
	claims int
}

func (c *contested) Claim(operationID string, caller capability.HandoffCaller) (func(), error) {
	if c.claims++; c.claims == 2 {
		if _, err := c.HandoffLifetime.Claim(operationID, caller); err != nil {
			return nil, err
		}
	}
	return c.HandoffLifetime.Claim(operationID, caller)
}

// Two calls carry one press. The other one may be sending the stop, so this one does
// not say that nothing was sent.
func TestAnOwnersStopTakenByAnotherCallBetweenItsWaysIsHeld(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Recheck = task.ErrIdentity
	lifetime := &contested{HandoffLifetime: e.Served.HandoffLifetime}
	e.Served.HandoffLifetime = lifetime
	o := e.owner((&handofffixture.OwnerWay{E: e.Engine}).StopsOnly())
	out, err := o.Stop(context.Background(), pressing(id, "stop"))
	if out != nil || !errors.Is(err, capability.ErrHandoffHeld) || lifetime.claims != 2 || e.Codex.Sent() != 1 {
		t.Fatal(out, err, lifetime.claims)
	}
}

// A live route that passes is the way, and the other one is not asked for.
func TestTheOwnersStopTakesTheLiveRouteWhileItPasses(t *testing.T) {
	e := start(t)
	id := e.created("op")
	way := (&handofffixture.OwnerWay{E: e.Engine}).StopsOnly()
	if out, err := e.owner(way).Stop(context.Background(), pressing(id, "stop")); err != nil || !out.Receipt.CancelRequested || way.Reduced != 0 {
		t.Fatal(out, err, way.Reduced)
	}
}

func TestAnOwnersStopWithoutAWayStoresNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	o := e.switchedOff().owner(&handofffixture.OwnerWay{E: e.Engine, Gone: true})
	stored := e.Bytes()
	out, err := o.Stop(context.Background(), pressing(id, "stop"))
	if out != nil || !errors.Is(err, task.ErrUnavailable) || errors.Is(err, task.ErrUnknown) || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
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
	out, err := o.Stop(context.Background(), pressing(id, "stop"))
	if err != nil || out.Receipt.State != task.Uncertain || out.Ended || e.Codex.Sent() != 2 {
		t.Fatal(out, err)
	}
	e.Codex.Lost = ""
	if out, err := o.Stop(context.Background(), pressing(id, "stop")); err != nil || out.Receipt.State != task.Uncertain || e.Codex.Sent() != 2 {
		t.Fatal("asked twice", out, err)
	}
	way.Gone = true
	if out, err := o.Stop(context.Background(), pressing(id, "stop")); out != nil || !errors.Is(err, task.ErrUnknown) || e.Codex.Sent() != 2 {
		t.Fatal(out, err)
	}
}

func TestAnOwnersStopKeepsTheProofsOfTheService(t *testing.T) {
	e := start(t)
	id := e.created("op")
	o := e.owner(&handofffixture.OwnerWay{E: e.Engine})
	for name, c := range map[string]struct {
		command StopCommand
		want    error
	}{
		"no operation":    {StopCommand{DeadlineMillis: deadline(), TaskID: id, DispatchID: "op"}, task.ErrInvalid},
		"no such task":    {pressing("t-000000000000000000000000", "stop"), task.ErrNotFound},
		"another's press": {pressing(id, "op"), task.ErrConflict},
	} {
		if out, err := o.Stop(context.Background(), c.command); out != nil || !errors.Is(err, c.want) || e.Codex.Sent() != 1 {
			t.Fatal(name, out, err)
		}
	}
	e.Grant.Capabilities.Cancel = false
	if out, err := o.Stop(context.Background(), pressing(id, "stop")); out != nil || !errors.Is(err, task.ErrUnsupported) || e.Codex.Sent() != 1 {
		t.Fatal("a stop without the proof of an interrupt", out, err)
	}
}
