package operation_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestIntentIsDoneAfterItsSave(t *testing.T) {
	d := profile(t)
	s, kept := d.opened()
	must(t, prepare(s, shared, one))
	kept.calls = nil
	result, err := s.Intent(background, service.IntentCommand{ID: one})
	must(t, err)
	if !result.Granted || result.Record.Phase != "dispatch_intent" || !strings.Contains(d.file(shared), `"phase": "dispatch_intent"`) {
		t.Fatal(result, d.file(shared))
	}
	if !slices.Equal(kept.calls, []string{"load", "save"}) {
		t.Fatal(kept.calls)
	}
}

// Only the call that stored the intent may send: a repeat, as after a lost
// answer, and another process are answered done and are not granted.
func TestAStoredIntentIsGrantedOnce(t *testing.T) {
	for _, at := range []operation.Journal{shared, deep} {
		d := profile(t)
		first, _ := d.opened()
		second, _ := d.opened()
		must(t, prepare(first, at, one))
		for i, c := range []struct {
			process *service.Service
			granted bool
		}{{first, true}, {first, false}, {first, false}, {second, false}} {
			result, err := c.process.Intent(background, service.IntentCommand{Journal: at, ID: one})
			must(t, err)
			if result.Granted != c.granted || result.Record.Phase != operation.Intended {
				t.Fatal(i, result)
			}
		}
		// A restart finds no intent to grant: it is retained as unknown.
		restarted, _ := d.process()
		recovered(t, restarted, at)
		if result, err := restarted.Intent(background, service.IntentCommand{Journal: at, ID: one}); result != nil || !errors.Is(err, operation.ErrTransition) {
			t.Fatal(result, err)
		}
	}
}

// An intent that is not proven allows no Send, though the file can be read and a
// later sync would succeed.
func TestAnUnprovenIntentNeverAllowsASend(t *testing.T) {
	for _, at := range []operation.Journal{shared, deep} {
		d := profile(t)
		s, kept := d.opened()
		must(t, prepare(s, at, one))
		kept.saved = landsUnknown
		result, err := s.Intent(background, service.IntentCommand{Journal: at, ID: one})
		if result != nil || !errors.Is(err, service.ErrUnconfirmed) || failure.Of(err) != failure.Unknown {
			t.Fatal(result, err)
		}
		if !strings.Contains(d.file(at), `"phase": "dispatch_intent"`) {
			t.Fatal("the save did not land", d.file(at))
		}
		kept.saved = nil
		for range 2 {
			result, err := s.Intent(background, service.IntentCommand{Journal: at, ID: one})
			if result != nil || !errors.Is(err, service.ErrUnconfirmed) {
				t.Fatal(result, err)
			}
		}
		// A restart reads the intent and retains it as unknown.
		restarted, _ := d.process()
		if got := recovered(t, restarted, at); got != "result_retained" || !strings.Contains(d.file(at), "outcome_unknown") {
			t.Fatal(got, d.file(at))
		}
		if err := intent(restarted, at, one); err == nil {
			t.Fatal("sent again")
		}
	}
}

// A repeat that could not be synced is doubted too.
func TestAnUnsyncedRepeatIsDoubted(t *testing.T) {
	d := profile(t)
	s, kept := d.opened()
	must(t, prepare(s, shared, one))
	must(t, intent(s, shared, one))
	kept.persist = func() error { return repo.ErrOperationUnknown }
	if err := intent(s, shared, one); !errors.Is(err, service.ErrUnconfirmed) {
		t.Fatal(err)
	}
	kept.persist = nil
	if err := intent(s, shared, one); !errors.Is(err, service.ErrUnconfirmed) {
		t.Fatal(err)
	}
}

// A refused intent leaves no doubt.
func TestARefusedIntentCanBeAskedAgain(t *testing.T) {
	d := profile(t)
	s, kept := d.opened()
	must(t, prepare(s, shared, one))
	kept.saved = func(func() error, repo.OperationHold) error { return repo.ErrOperationUnsaved }
	if err := intent(s, shared, one); !errors.Is(err, service.ErrUnavailable) {
		t.Fatal(err)
	}
	kept.saved = nil
	must(t, intent(s, shared, one))
}

// A doubt lasts as long as the process: a later one does not replace it, and
// acknowledging the operation does not lift it.
func TestEveryDoubtIsKept(t *testing.T) {
	d := profile(t)
	s, kept := d.opened()
	for _, id := range []string{one, other} {
		must(t, prepare(s, shared, id))
		kept.saved = landsUnknown
		if err := intent(s, shared, id); !errors.Is(err, service.ErrUnconfirmed) {
			t.Fatal(err)
		}
		kept.saved = nil
		must(t, retain(s, shared, id))
		must(t, acknowledge(s, shared, id))
	}
	for _, id := range []string{one, other} {
		must(t, prepare(s, shared, id))
		result, err := s.Intent(background, service.IntentCommand{ID: id})
		if result != nil || !errors.Is(err, service.ErrUnconfirmed) {
			t.Fatal(id, result, err)
		}
		must(t, discard(s, shared, id))
	}
}
