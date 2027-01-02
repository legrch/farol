package ledger

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
)

func TestNothingChangesBeforeItsRecovery(t *testing.T) {
	d := profile(t)
	s, kept := d.process()
	if err := prepare(s, one); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if len(kept.calls) != 0 {
		t.Fatal(kept.calls)
	}
	_, err := s.Recover(background, capabilityport.RecoverLedgerParams{
		Fresh:     false,
		Partition: "",
	})
	must(t, err)
	must(t, prepare(s, one))
}

// A second recovery would take an intent of this process for an interrupted one.
func TestTheJournalIsRecoveredOnce(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	must(t, prepare(s, one))
	must(t, intent(s, one))
	if _, err := s.Recover(background, capabilityport.RecoverLedgerParams{
		Fresh:     false,
		Partition: "",
	}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if !strings.Contains(d.file(), `"phase": "dispatch_intent"`) {
		t.Fatal(d.file())
	}
	must(t, retain(s, one))
}

func TestAFreshStartKeepsAnEarlierHistoryAsItIs(t *testing.T) {
	d := profile(t)
	first, _ := d.opened()
	must(t, prepare(first, one))
	must(t, intent(first, one))
	before := d.file()

	s, kept := d.process()
	result, err := s.Recover(background, capabilityport.RecoverLedgerParams{
		Fresh:     true,
		Partition: "",
	})
	must(t, err)
	if result.Outstanding || result.Record != (operation.Record{}) || !slices.Equal(kept.calls, []string{"load"}) {
		t.Fatal(result, kept.calls)
	}
	if err := retain(s, one); !errors.Is(err, ErrUnavailable) || d.file() != before {
		t.Fatal(err)
	}
	record, err := s.FindRecord(background)
	must(t, err)
	if record == nil || record.Phase != operation.Intended {
		t.Fatal(record)
	}

	// A fresh start over nothing takes changes.
	empty := profile(t)
	s, _ = empty.process()
	_, err = s.Recover(background, capabilityport.RecoverLedgerParams{
		Fresh:     true,
		Partition: "",
	})
	must(t, err)
	must(t, prepare(s, one))
}

// A message may have left, or its result was not delivered: however often the
// app starts over it, the shared journal takes nothing and the file stays.
func TestAFreshStartStaysClosedOverWhatIsNotSettled(t *testing.T) {
	result := func(state operation.State, before bool) func(*testing.T, *Capability) {
		return func(t *testing.T, s *Capability) {
			t.Helper()
			if !before {
				must(t, intent(s, one))
			}
			_, err := s.Retain(background, capabilityport.RetainLedgerParams{
				ID:             one,
				Result:         operation.Result{State: state},
				BeforeDispatch: before,
			})
			must(t, err)
		}
	}
	for name, reach := range map[string]func(*testing.T, *Capability){
		"intended":                   func(t *testing.T, s *Capability) { must(t, intent(s, one)) },
		"completed":                  result(operation.Completed, false),
		"unknown":                    result(operation.OutcomeUnknown, false),
		"failed after the intent":    result(operation.FailedBeforeSubmit, false),
		"signed out after it":        result(operation.NotAuthenticated, false),
		"refused before the intent":  result(operation.FailedBeforeSubmit, true),
		"signed out before the Send": result(operation.NotAuthenticated, true),
	} {
		d := profile(t)
		first, _ := d.opened()
		must(t, prepare(first, one))
		reach(t, first)
		before := d.file()
		for range 2 {
			s, _ := d.process()
			got, err := s.Recover(background, capabilityport.RecoverLedgerParams{
				Fresh:     true,
				Partition: "",
			})
			must(t, err)
			if got.Outstanding {
				t.Error(name, "delivered", got.Record)
			}
			for _, run := range []func() error{
				func() error { return prepare(s, other) },
				func() error { return intent(s, one) },
				func() error { return acknowledge(s, one) },
			} {
				if err := run(); !errors.Is(err, ErrUnavailable) {
					t.Error(name, "open", err)
				}
			}
			if d.file() != before {
				t.Error(name, "changed", d.file())
			}
		}
	}
}

// What cannot be read is never taken for nothing.
func TestAFreshStartOverAnUnreadRecordLeavesTheJournalClosed(t *testing.T) {
	newer := `{"schema":2,"operationId":"` + one + `","kind":"readonly","phase":"delivery_acknowledged",` +
		`"createdAt":"2026-12-01T10:00:00.000Z","updatedAt":"2026-12-01T10:00:00.000Z","result":null}`
	for name, text := range map[string]string{
		"cut short": "{",
		"newer":     newer,
	} {
		d := profile(t)
		must(t, os.MkdirAll(filepath.Dir(d.path()), 0o700))
		must(t, os.WriteFile(d.path(), []byte(text), 0o600))
		s, _ := d.process()
		if _, err := s.Recover(background, capabilityport.RecoverLedgerParams{
			Fresh:     true,
			Partition: "",
		}); !errors.Is(err, errCorrupt) {
			t.Error(name, err)
		}
		if err := prepare(s, other); !errors.Is(err, ErrUnavailable) || d.file() != text {
			t.Error(name, "open", err)
		}
	}
}

func freshly(t *testing.T, d *disk) (*Capability, *store) {
	t.Helper()
	s, kept := d.process()
	got, err := s.Recover(background, capabilityport.RecoverLedgerParams{
		Fresh:     true,
		Partition: "",
	})
	must(t, err)
	if got.Outstanding || got.Record != (operation.Record{}) {
		t.Fatal("a fresh start delivers nothing", got)
	}
	return s, kept
}

// One whole operation: its preview, its one permit, its result and delivery.
func operated(t *testing.T, s *Capability, id string) {
	t.Helper()
	must(t, prepare(s, id))
	intentResult, err := s.Intent(background, id)
	must(t, err)
	got, granted := intentResult.Record, intentResult.Granted
	if !granted {
		t.Fatal("not granted", got)
	}
	must(t, retain(s, id))
	must(t, acknowledge(s, id))
}

func TestAFreshStartAfterADeliveredOperationTakesTheNextOne(t *testing.T) {
	d := profile(t)
	first, _ := freshly(t, d)
	operated(t, first, one)
	delivered := d.file()

	s, kept := freshly(t, d)
	if !slices.Equal(kept.calls, []string{"load"}) || d.file() != delivered {
		t.Fatal("the start changed the record", kept.calls, d.file())
	}
	// The delivered operation is never sent again.
	if err := intent(s, one); !errors.Is(err, domain.ErrOperationTransition) {
		t.Fatal(err)
	}
	operated(t, s, other)

	s, _ = freshly(t, d)
	must(t, prepare(s, one))
}

// The app stops after each write of an operation, and twice starts over it.
func TestAFreshStartAfterEachWrite(t *testing.T) {
	steps := []func(*Capability, string) error{prepare, intent, retain, acknowledge}
	for name, c := range map[string]struct {
		written int
		open    bool
	}{
		"prepare":     {1, true},
		"intent":      {2, false},
		"retain":      {3, false},
		"acknowledge": {4, true},
	} {
		d := profile(t)
		first, _ := freshly(t, d)
		for _, step := range steps[:c.written] {
			must(t, step(first, one))
		}
		left := d.file()

		s, _ := freshly(t, d)
		started := d.file()
		switch {
		case name == "prepare":
			// The preview is discarded: its message never left.
			if !strings.Contains(started, `"phase": "delivery_acknowledged"`) || !strings.Contains(started, one) {
				t.Fatal(name, started)
			}
		case started != left:
			t.Fatal(name, "changed", started)
		}
		s, _ = freshly(t, d)
		if d.file() != started {
			t.Fatal(name, "the second start changed the record")
		}
		if err := intent(s, one); err == nil {
			t.Fatal(name, "sends again")
		}
		err := prepare(s, other)
		if c.open {
			must(t, err)
		} else if !errors.Is(err, ErrUnavailable) || d.file() != started {
			t.Fatal(name, "open", err)
		}
	}
}

// A preview that another process still shows is discarded, never sent: its owner
// is refused the permit.
func TestAFreshStartDiscardsAPreviewBeforeItCanBeSent(t *testing.T) {
	d := profile(t)
	first, _ := freshly(t, d)
	must(t, prepare(first, one))
	second, _ := freshly(t, d)
	if err := intent(first, one); !errors.Is(err, domain.ErrOperationTransition) {
		t.Fatal(err)
	}
	must(t, prepare(second, other))
	if err := intent(first, one); !errors.Is(err, domain.ErrOperationNotFound) {
		t.Fatal(err)
	}
}

// The owner of a preview stores its intent after the start has read the preview.
func TestAStartNeverDiscardsAnIntentStoredMeanwhile(t *testing.T) {
	for name, c := range map[string]struct {
		fresh bool
		phase string
		next  error
	}{
		"fresh": {true, `"phase": "dispatch_intent"`, ErrUnavailable},
		// Any other start keeps the intent it now finds as an unknown result.
		"not fresh": {false, `"state": "outcome_unknown"`, domain.ErrOperationActive},
	} {
		d := profile(t)
		first, _ := freshly(t, d)
		must(t, prepare(first, one))
		second, kept := d.process()
		kept.read = func() { must(t, intent(first, one)) }
		_, err := second.Recover(background, capabilityport.RecoverLedgerParams{
			Fresh:     c.fresh,
			Partition: "",
		})
		must(t, err)
		if !strings.Contains(d.file(), c.phase) || !strings.Contains(d.file(), one) {
			t.Fatal(name, "the intent is gone", d.file())
		}
		if err := prepare(second, other); !errors.Is(err, c.next) {
			t.Error(name, err)
		}
	}
}

// Only the discard of a preview asks for the lease, and without it the start
// writes nothing.
func TestAStartThatCannotTakeTheLeaseKeepsAPreview(t *testing.T) {
	for _, fresh := range []bool{true, false} {
		for name, held := range map[string]*lending{
			"busy":            {busy: true},
			"cannot be used":  {err: clientport.ErrLeaseUnavailable},
			"lost on arrival": {verify: clientport.ErrLeaseLost},
		} {
			d := profile(t)
			first, _ := freshly(t, d)
			must(t, prepare(first, one))
			before := d.file()
			records, err := operationrepo.New(d.state)
			must(t, err)
			s, err := New(Deps{
				SaveObservation: savedObservation,
				Gate:            &sync.Mutex{},
				Records:         records,
				Lease:           held,
				Clock:           d.clock,
				Log:             d.log,
			})
			must(t, err)
			result, err := s.Recover(background, capabilityport.RecoverLedgerParams{
				Fresh:     fresh,
				Partition: "",
			})
			if result != nil || !errors.Is(err, errExcluded) || failure.Of(err) != failure.Refused {
				t.Error(fresh, name, result, err)
			}
			if err := discard(s, one); !errors.Is(err, ErrUnavailable) || d.file() != before {
				t.Error(fresh, name, "open", err)
			}
		}
	}
	d := profile(t)
	first, _ := freshly(t, d)
	operated(t, first, one)
	promotion(t, d)
	freshly(t, d)
}

func TestAPreviewThatAFreshStartCannotDiscardLeavesTheJournalClosed(t *testing.T) {
	for name, c := range map[string]struct {
		save func(func() error, repoport.OperationHold) error
		want error
		kind failure.Kind
	}{
		"not saved": {func(func() error, repoport.OperationHold) error { return repoport.ErrOperationUnsaved }, ErrUnavailable, failure.Refused},
		"unproven":  {landsUnknown, errUnconfirmed, failure.Unknown},
	} {
		d := profile(t)
		first, _ := freshly(t, d)
		must(t, prepare(first, one))
		s, kept := d.process()
		kept.saved = c.save
		result, err := s.Recover(background, capabilityport.RecoverLedgerParams{
			Fresh:     true,
			Partition: "",
		})
		if result != nil || !errors.Is(err, c.want) || failure.Of(err) != c.kind {
			t.Error(name, result, err)
		}
		kept.saved = nil
		if err := prepare(s, other); !errors.Is(err, ErrUnavailable) {
			t.Error(name, "open", err)
		}
	}
}

func TestARecoveryThatFailsLeavesTheJournalClosed(t *testing.T) {
	for name, c := range map[string]struct {
		fresh bool
		spoil func(*store)
		want  error
		kind  failure.Kind
	}{
		"unreadable": {false, func(s *store) { s.loaded = func() error { return repoport.ErrOperationUnreadable } }, ErrUnavailable, failure.Refused},
		"unsafe":     {true, func(s *store) { s.loaded = func() error { return repoport.ErrOperationUnsafe } }, errUnsafe, failure.Refused},
		"corrupt":    {false, func(s *store) { s.loaded = func() error { return repoport.ErrOperationCorrupt } }, errCorrupt, failure.Refused},
		"unsaved": {false, func(s *store) {
			s.saved = func(func() error, repoport.OperationHold) error { return repoport.ErrOperationUnsaved }
		}, ErrUnavailable, failure.Refused},
		"unproven": {false, func(s *store) { s.saved = landsUnknown }, errUnconfirmed, failure.Unknown},
	} {
		d := profile(t)
		first, _ := d.opened()
		must(t, prepare(first, one))
		must(t, intent(first, one))
		s, kept := d.process()
		c.spoil(kept)
		result, err := s.Recover(background, capabilityport.RecoverLedgerParams{
			Fresh:     c.fresh,
			Partition: "",
		})
		if result != nil || !errors.Is(err, c.want) || failure.Of(err) != c.kind {
			t.Error(name, result, err)
		}
		kept.loaded, kept.saved = nil, nil
		if err := retain(s, one); !errors.Is(err, ErrUnavailable) {
			t.Error(name, "open", err)
		}
	}
}
