package lifecycle

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestOnlyTheNewestStopOfThisOwnerIsConfirmed(t *testing.T) {
	var state State
	// A marker left by another owner: confirmed here, but no proof of a Stop.
	if !state.Unconfirmed(true) || state.Unconfirmed(false) {
		t.Fatal("inherited stop")
	}
	if err := state.Confirm(state.Observed()); err != nil || state.Unconfirmed(true) {
		t.Fatal(err)
	}
	if _, ok := state.Proof(); ok {
		t.Fatal("proof without a stop")
	}
	state.Stop()
	seen := state.Observed()
	state.Stop()
	if err := state.Confirm(seen); !errors.Is(err, domain.ErrLifecycleStop) || !state.Unconfirmed(true) {
		t.Fatal("an older stop confirmed", err)
	}
	seen = state.Observed()
	admit(t, &state)
	if err := state.Confirm(seen); !errors.Is(err, domain.ErrLifecycleStop) {
		t.Fatal("confirmed over a preparation", err)
	}
	if err := state.Confirm(state.Observed()); err != nil {
		t.Fatal(err)
	}
	if proof, ok := state.Proof(); !ok || proof != (Confirmed{
		Stop:        2,
		Preparation: 1,
	}) {
		t.Fatal(proof, ok)
	}
	admit(t, &state)
	if _, ok := state.Proof(); ok || !state.Unconfirmed(true) {
		t.Fatal("a preparation keeps no acknowledgement")
	}
}

func TestAFreshStartPassesAStopAndAcknowledgesNothing(t *testing.T) {
	var state State
	state.Stop()
	if err := state.Confirm(state.Observed()); err != nil {
		t.Fatal(err)
	}
	state.Fresh()
	if _, ok := state.Proof(); ok || state.Unconfirmed(true) {
		t.Fatal("fresh")
	}
	state.Stop()
	if !state.Unconfirmed(true) {
		t.Fatal("a newer stop was passed")
	}
	state.Fresh()
	state.Stale()
	if !state.Unconfirmed(true) {
		t.Fatal("a failed start passed the stop")
	}
}

func TestSuperseded(t *testing.T) {
	var state State
	admitted := state.Stops()
	admit(t, &state)
	if state.Superseded(admitted) {
		t.Fatal("no stop arrived")
	}
	state.Stop()
	if !state.Superseded(admitted) {
		t.Fatal("the stop did not win")
	}
}

// A preparation that starts to write takes back a confirmation made since it
// was counted, and one that is still being proven.
func TestAPublishingPreparationTakesAConfirmationBack(t *testing.T) {
	var s State
	s.Stop()
	admit(t, &s)
	seen := s.Observed()
	if err := s.Confirm(seen); err != nil {
		t.Fatal(err)
	}
	s.Publish()
	if _, ok := s.Proof(); ok {
		t.Fatal("the confirmation stayed")
	}
	if err := s.Confirm(seen); !errors.Is(err, domain.ErrLifecycleStop) {
		t.Fatal(err)
	}
	if err := s.Confirm(s.Observed()); err != nil {
		t.Fatal(err)
	}
}

// admit counts a preparation asked under the current revision.
func admit(t *testing.T, s *State) {
	t.Helper()
	if err := s.Prepare(s.Stops()); err != nil {
		t.Fatal(err)
	}
}

// What was asked before a Stop neither forgets nor confirms anything.
func TestARevisionOlderThanTheNewestStopIsOvertaken(t *testing.T) {
	var s State
	s.Stop()
	if err := s.Confirm(s.Observed()); err != nil {
		t.Fatal(err)
	}
	if err := s.Prepare(0); !errors.Is(err, domain.ErrLifecycleStopped) {
		t.Fatal(err)
	}
	if _, ok := s.Proof(); !ok {
		t.Fatal("a refused preparation forgot the confirmation")
	}
	if _, err := s.Confirming(0); !errors.Is(err, domain.ErrLifecycleStop) {
		t.Fatal(err)
	}
	if seen, err := s.Confirming(1); err != nil || seen != s.Observed() {
		t.Fatal(seen, err)
	}
}
