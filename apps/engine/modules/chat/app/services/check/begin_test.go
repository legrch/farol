package check

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/check"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestACheckIsRecordedBeforeItsMessageIsGiven(t *testing.T) {
	s, e := made(t)
	got, err := s.Begin(ctx, BeginCommand{ID: one, Kind: check.Connection, App: "Farol"})
	if err != nil || got.Message != check.Message(check.Connection, "Farol", one) || got.App != "Farol" {
		t.Fatal(got, err)
	}
	did(t, e, "prepare")
	// Neither a repeat nor another check comes beside one that has not ended.
	for _, id := range []string{one, other} {
		if err := begin(s, id); err != ErrUnavailable {
			t.Fatal(err)
		}
	}
	did(t, e)
}

func TestAMalformedCheckIsNotRecorded(t *testing.T) {
	s, e := made(t)
	for _, cmd := range []BeginCommand{{ID: one, Kind: "attachment", App: "Farol"}, {ID: one}} {
		if got, err := s.Begin(ctx, cmd); got != nil || err != ErrUnavailable {
			t.Fatal(got, err)
		}
	}
	did(t, e)
}

// The window may show no app yet: the check goes through the one that Computer
// names, and its answer says which.
func TestACheckThatNamesNoAppGoesThroughTheChosenOne(t *testing.T) {
	s, e := made(t)
	got, err := s.Begin(ctx, BeginCommand{ID: one, Kind: check.Deep})
	if err != nil || got.App != "Farol" || got.Message != check.Message(check.Deep, "Farol", one) {
		t.Fatal(got, err)
	}
	did(t, e, "prepare")
}

// A refused record leaves nothing; one that may be stored ends the checks of this
// process.
func TestARecordThatIsNotProvenEndsTheChecks(t *testing.T) {
	for _, row := range []struct {
		fault, next error
	}{{refused, nil}, {unknown, ErrUnavailable}, {errors.New("anything"), ErrUnavailable}} {
		s, e := made(t)
		e.fail["prepare"] = row.fault
		if err := begin(s, one); err != row.fault {
			t.Fatal(err)
		}
		if _, err := s.Intent(ctx, IntentCommand{ID: one}); err != ErrUnavailable {
			t.Fatal(err)
		}
		delete(e.fail, "prepare")
		if err := begin(s, other); err != row.next {
			t.Fatal(row, err)
		}
	}
}

// A connection that cannot carry the check, or is for another app, leaves
// nothing: the same check begins once it can.
func TestAConnectionThatCannotCarryACheckRecordsNothing(t *testing.T) {
	cause := failure.New(failure.Refused, "CONNECTION_CHECK_RUNTIME_NOT_RUNNING")
	for want, set := range map[error]func(*effects){
		cause:      func(e *effects) { e.over, e.cause = peer.Connection{}, cause },
		ErrChanged: func(e *effects) { e.over.App = "Another" },
	} {
		s, e := made(t)
		set(e)
		if got, err := s.Begin(ctx, BeginCommand{ID: one, Kind: check.Deep, App: "Farol"}); got != nil || err != want {
			t.Fatal(want, got, err)
		}
		did(t, e)
		e.over, e.cause = running, nil
		if err := begin(s, one); err != nil {
			t.Fatal(want, err)
		}
		did(t, e, "prepare")
		// A held check is answered as such, whatever the connection is now.
		e.cause = cause
		if err := begin(s, other); err != ErrUnavailable {
			t.Fatal(want, err)
		}
	}
}

func TestAnUnreadTaskBlocksPreparationUntilItsDelivery(t *testing.T) {
	s, e := made(t)
	if _, err := s.Begin(ctx, BeginCommand{ID: one, Kind: check.Deep, Unread: true}); err != ErrUnread {
		t.Fatal(err)
	}
	e.previous = operation.Record{ID: other, Phase: operation.Retained}
	if err := begin(s, one); err != ErrUnread {
		t.Fatal(err)
	}
	e.fail["read"] = unknown
	if err := begin(s, one); err != ErrUnavailable {
		t.Fatal(err)
	}
	did(t, e)
	delete(e.fail, "read")
	e.previous.Phase = operation.Acknowledged
	if err := begin(s, one); err != nil {
		t.Fatal(err)
	}
	did(t, e, "prepare")
}
