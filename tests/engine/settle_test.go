//go:build darwin || linux

package engine

import (
	"os"
	"path/filepath"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// An engine that is killed while a start is under way leaves no client behind,
// and the next one over the same profile connects.
func TestTheNextEngineConnectsAfterAKillDuringAStart(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.push(client, 1, false)
	e.choose(client)
	hold := fx.write(t, filepath.Join("home", holdName), "")
	e.start("computer.connector.connect", saved, "connect")
	first := fx.begun(t, 1)
	e.kill(t)
	gone(t, first)
	must(t, os.Remove(hold))

	next := fx.start(t)
	next.publish("publish-next")
	next.reconnect()
	next.end(t)
}

// A start whose end is not known stays unknown for as long as its engine lives,
// the owner's Stop included: that engine cannot tell what became of it. The next
// engine can, and connects.
func TestAnUnknownStartEndsWithItsEngine(t *testing.T) {
	t.Parallel()
	const uncertain = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.push(client, 1, false)
	e.choose(client)
	fail := fx.write(t, filepath.Join("home", failName), "")
	made := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected", e.ok("computer.connector.connect", saved, "connect"))
	if made.Status != "unknown" || value(made.Code) != uncertain {
		t.Fatalf("the start: %s %s", made.Status, value(made.Code))
	}
	must(t, os.Remove(fail))
	stopped := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "stop"))
	// Its tunnel owner holds the effect, so this engine confirms no Stop either.
	if stopped.Status != "unknown" || value(stopped.Code) != "CONNECTOR_STOP_UNCONFIRMED" {
		t.Fatalf("the stop: %s %s", stopped.Status, value(stopped.Code))
	}
	if got := e.starts("start", "again"); got != "refused CONNECTOR_STOP_UNCONFIRMED" {
		t.Fatal("a start in the engine that does not know:", got)
	}
	e.kill(t)

	next := fx.start(t)
	next.publish("publish-next")
	next.reconnect()
	if ran := fx.runs(t); len(ran) != 1 {
		t.Fatalf("the client ran %d times", len(ran))
	}
	next.end(t)
	gone(t, fx.runs(t)[0])
}

// A client that published its health and never got ready is still at work, so
// its start is unknown. The owner's Stop ends it, and the same engine connects
// again. The engine waits its whole readiness time first.
func TestTheOwnersStopSettlesAStartThatNeverGotReady(t *testing.T) {
	t.Parallel()
	const uncertain = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.push(client, 1, false)
	e.choose(client)
	unready := fx.write(t, filepath.Join("home", unreadyName), "")
	made := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected", e.ok("computer.connector.connect", saved, "connect"))
	if made.Status != "unknown" || value(made.Code) != uncertain {
		t.Fatalf("the start: %s %s", made.Status, value(made.Code))
	}
	must(t, os.Remove(unready))
	stopped := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "stop"))
	if stopped.Status != "done" {
		t.Fatalf("the stop: %s %s", stopped.Status, value(stopped.Code))
	}
	gone(t, fx.runs(t)[0])
	if got := e.starts("start", "again"); got != "done" {
		t.Fatal("a start after the Stop:", got)
	}
	e.end(t)
}
