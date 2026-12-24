//go:build darwin || linux

package engine

import (
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// An update and a relaunch start an engine while the one before is still
// ending. It waits for that one's locks and then serves.
func TestASecondEngineWaitsForTheOneThatIsEnding(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	first := fx.start(t)
	first.approve(fx.workspace, "read")

	second := fx.launch(t)
	asked := second.start("core.handshake", greeting(), "")
	time.Sleep(1500 * time.Millisecond)
	first.end(t)
	second.greeted(t, second.outcome(asked))
}

// A first engine that goes on is a second app, and the refusal says that and
// not that something took too long, whether or not ChatGPT is connected to it.
func TestASecondEngineIsRefusedByOneThatGoesOn(t *testing.T) {
	t.Parallel()
	for name, connected := range map[string]bool{"alone": false, "connected": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			first := fx.start(t)
			first.approve(fx.workspace, "read")
			if connected {
				first.connect()
			}

			began := time.Now()
			second := fx.launch(t)
			second.ended = true
			select {
			case <-second.exited:
			case <-time.After(answerBound):
				t.Fatal("the second engine stayed")
			}
			if took := time.Since(began); took < 4*time.Second || took > 10*time.Second {
				t.Errorf("refused after %s", took)
			}
			if said := second.stderr.String(); second.exit == nil || !strings.Contains(said, "another Farol") || strings.Contains(said, "deadline") {
				t.Errorf("ended with %v: %s", second.exit, said)
			}
			// The first is untouched by it.
			first.ok("computer.launch.observe", struct{}{}, "")
		})
	}
}

// The halt of a closing engine waits for its members and then has to have the
// launch root to itself to confirm. A successor takes none of it while the
// closing engine still holds the store, so neither waits out the other.
func TestAClosingEngineConfirmsItsHaltBeforeItsSuccessorStarts(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	first := fx.start(t)
	first.approve(fx.workspace, "read")
	member := first.connect()

	// The desktop quits: the halt is asked, and the member stays for a moment.
	halt := first.start("computer.connector.stop", wire.ComputerConnectorStop{Kind: "quit"}, "quit")
	time.Sleep(500 * time.Millisecond)
	second := fx.launch(t)
	asked := second.start("core.handshake", greeting(), "")
	time.Sleep(time.Second)
	must(t, member.stream.Close())
	stopped := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped", first.outcome(halt))
	if stopped.Status != "done" {
		t.Errorf("the halt of the closing engine: %s %s", stopped.Status, value(stopped.Code))
	}
	first.end(t)
	second.greeted(t, second.outcome(asked))
}
