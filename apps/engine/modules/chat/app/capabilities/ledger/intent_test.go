package ledger

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestIntentIsDoneAfterItsSave(t *testing.T) {
	d := profile(t)
	s, kept := d.opened()
	must(t, prepare(s, one))
	kept.calls = nil
	intentResult, err := s.Intent(background, one)
	must(t, err)
	record, granted := intentResult.Record, intentResult.Granted
	if !granted || record.Phase != "dispatch_intent" || !strings.Contains(d.file(), `"phase": "dispatch_intent"`) {
		t.Fatal(record, d.file())
	}
	if !slices.Equal(kept.calls, []string{"load", "save"}) {
		t.Fatal(kept.calls)
	}
}

// Only the call that stored the intent may send: a repeat, as after a lost
// answer, and another process are answered done and are not granted.
func TestAStoredIntentIsGrantedOnce(t *testing.T) {
	{
		d := profile(t)
		first, _ := d.opened()
		second, _ := d.opened()
		must(t, prepare(first, one))
		for i, c := range []struct {
			process *Capability
			granted bool
		}{{first, true}, {first, false}, {first, false}, {second, false}} {
			intentResult, err := c.process.Intent(background, one)
			must(t, err)
			record, granted := intentResult.Record, intentResult.Granted
			if granted != c.granted || record.Phase != operation.Intended {
				t.Fatal(i, record, granted)
			}
		}
		// A restart finds no intent to grant: it is retained as unknown.
		restarted, _ := d.process()
		recovered(t, restarted)
		if intentResult, err := restarted.Intent(background, one); intentResult != nil || !errors.Is(err, domain.ErrOperationTransition) {
			t.Fatal(intentResult, err)
		}
	}
}

// An intent that is not proven allows no Send, though the file can be read and a
// later sync would succeed.
func TestAnUnprovenIntentNeverAllowsASend(t *testing.T) {
	{
		d := profile(t)
		s, kept := d.opened()
		must(t, prepare(s, one))
		kept.saved = landsUnknown
		intentResult, err := s.Intent(background, one)
		if intentResult != nil || !errors.Is(err, errUnconfirmed) || failure.Of(err) != failure.Unknown {
			t.Fatal(intentResult, err)
		}
		if !strings.Contains(d.file(), `"phase": "dispatch_intent"`) {
			t.Fatal("the save did not land", d.file())
		}
		kept.saved = nil
		for range 2 {
			intentResult, err := s.Intent(background, one)
			if intentResult != nil || !errors.Is(err, errUnconfirmed) {
				t.Fatal(intentResult, err)
			}
		}
		// A restart reads the intent and retains it as unknown.
		restarted, _ := d.process()
		if got := recovered(t, restarted); got != "result_retained" || !strings.Contains(d.file(), "outcome_unknown") {
			t.Fatal(got, d.file())
		}
		if err := intent(restarted, one); err == nil {
			t.Fatal("sent again")
		}
	}
}

// A repeat that could not be synced is doubted too.
func TestAnUnsyncedRepeatIsDoubted(t *testing.T) {
	d := profile(t)
	s, kept := d.opened()
	must(t, prepare(s, one))
	must(t, intent(s, one))
	kept.persist = func() error { return repoport.ErrOperationUnknown }
	if err := intent(s, one); !errors.Is(err, errUnconfirmed) {
		t.Fatal(err)
	}
	kept.persist = nil
	if err := intent(s, one); !errors.Is(err, errUnconfirmed) {
		t.Fatal(err)
	}
}

// A refused intent leaves no doubt.
func TestARefusedIntentCanBeAskedAgain(t *testing.T) {
	d := profile(t)
	s, kept := d.opened()
	must(t, prepare(s, one))
	kept.saved = func(func() error, repoport.OperationHold) error { return repoport.ErrOperationUnsaved }
	if err := intent(s, one); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	kept.saved = nil
	must(t, intent(s, one))
}

// A doubt lasts as long as the process: a later one does not replace it, and
// acknowledging the operation does not lift it.
func TestEveryDoubtIsKept(t *testing.T) {
	d := profile(t)
	s, kept := d.opened()
	for _, id := range []string{one, other} {
		must(t, prepare(s, id))
		kept.saved = landsUnknown
		if err := intent(s, id); !errors.Is(err, errUnconfirmed) {
			t.Fatal(err)
		}
		kept.saved = nil
		must(t, retain(s, id))
		must(t, acknowledge(s, id))
	}
	for _, id := range []string{one, other} {
		must(t, prepare(s, id))
		intentResult, err := s.Intent(background, id)
		if intentResult != nil || !errors.Is(err, errUnconfirmed) {
			t.Fatal(id, intentResult, err)
		}
		must(t, discard(s, id))
	}
}
