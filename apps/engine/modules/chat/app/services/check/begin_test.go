package check

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/check"
)

func TestACheckIsRecordedBeforeItsMessageIsGiven(t *testing.T) {
	s, e := made(t)
	got, err := s.Begin(ctx, BeginCommand{ID: one, Kind: check.Connection, App: "Farol"})
	if err != nil || got.Message != check.Message(check.Connection, "Farol", one) {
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
	for _, cmd := range []BeginCommand{{ID: one, Kind: "attachment", App: "Farol"}, {ID: one, Kind: check.Deep}} {
		if got, err := s.Begin(ctx, cmd); got != nil || err != ErrUnavailable {
			t.Fatal(got, err)
		}
	}
	did(t, e)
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
