package publication

import (
	"errors"
	"testing"
)

func TestHoldPublicationRunsUnderTheEffectsGate(t *testing.T) {
	h := newHarness(t)
	session := Session[int]{Publications: h.svc}
	held := false
	if err := session.HoldPublication(func() error { held = mutexHeld(&h.effects); return nil }); err != nil || !held {
		t.Fatal(err, held)
	}
	refused := errors.New("refused")
	if err := session.HoldPublication(func() error { return refused }); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if err := session.HoldPublication(nil); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	if mutexHeld(&h.effects) {
		t.Fatal("effects left held")
	}
}
