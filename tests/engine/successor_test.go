//go:build darwin || linux

package engine

import (
	"strings"
	"testing"
	"time"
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
// not that something took too long.
func TestASecondEngineIsRefusedByOneThatGoesOn(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	first := fx.start(t)
	first.approve(fx.workspace, "read")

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
}
