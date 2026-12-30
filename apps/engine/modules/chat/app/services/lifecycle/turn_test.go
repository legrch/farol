package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestInvalidClosedChangeCannotTouchJournalOrAnotherRoute(t *testing.T) {
	s, j, _, _ := owner(t)
	h := admit(t, s, "1")
	if _, err := applyOn(s, context.Background(), h, change{Action: "dispatch"}); !errors.Is(err, Invalid) {
		t.Fatal("arbitrary dispatch admitted", err)
	}
	if _, err := applyOn(s, context.Background(), h, change{Action: actionEnqueue, ResultID: "unused"}); !errors.Is(err, Invalid) {
		t.Fatal("irrelevant input accepted", err)
	}
	other := turn.Binding{Reservation: turn.Reservation{Identity: route("other").Identity()}}
	if _, err := applyOn(s, context.Background(), h, change{Action: actionAccept, Binding: other}); !errors.Is(err, errMismatch) {
		t.Fatal("crossed route", err)
	}
	if j.count() != 1 {
		t.Fatal("invalid change persisted")
	}
}
