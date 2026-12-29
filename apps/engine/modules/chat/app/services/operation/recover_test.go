package operation_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
)

func TestNothingChangesBeforeItsRecovery(t *testing.T) {
	d := profile(t)
	s, kept := d.process()
	for _, journal := range []operation.Journal{shared, deep} {
		if err := prepare(s, journal, one); !errors.Is(err, service.ErrUnavailable) {
			t.Fatal(err)
		}
	}
	if len(kept.calls) != 0 {
		t.Fatal(kept.calls)
	}
	// Each recovery opens its own journals only.
	_, err := s.Recover(background, service.RecoverCommand{})
	must(t, err)
	must(t, prepare(s, shared, one))
	if err := prepare(s, deep, one); !errors.Is(err, service.ErrUnavailable) {
		t.Fatal(err)
	}
	_, err = s.RecoverDeep(background, service.RecoverDeepCommand{})
	must(t, err)
	must(t, prepare(s, deep, one))
}

// A second recovery would take an intent of this process for an interrupted one.
func TestEachIsRecoveredOnce(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	must(t, prepare(s, shared, one))
	must(t, intent(s, shared, one))
	must(t, prepare(s, deep, one))
	must(t, intent(s, deep, one))
	if _, err := s.Recover(background, service.RecoverCommand{}); !errors.Is(err, service.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := s.RecoverDeep(background, service.RecoverDeepCommand{}); !errors.Is(err, service.ErrUnavailable) {
		t.Fatal(err)
	}
	for _, journal := range []operation.Journal{shared, deep} {
		if !strings.Contains(d.file(journal), `"phase": "dispatch_intent"`) {
			t.Fatal(d.file(journal))
		}
		must(t, retain(s, journal, one))
	}
}

func TestAFreshStartKeepsAnEarlierHistoryAsItIs(t *testing.T) {
	d := profile(t)
	first, _ := d.opened()
	must(t, prepare(first, shared, one))
	must(t, intent(first, shared, one))
	before := d.file(shared)

	s, kept := d.process()
	result, err := s.Recover(background, service.RecoverCommand{Fresh: true})
	must(t, err)
	if result.Outstanding || result.Record != (operation.Record{}) || !slices.Equal(kept.calls, []string{"load"}) {
		t.Fatal(result, kept.calls)
	}
	if err := retain(s, shared, one); !errors.Is(err, service.ErrUnavailable) || d.file(shared) != before {
		t.Fatal(err)
	}
	read, err := s.Read(background, service.ReadQuery{})
	must(t, err)
	if !read.Found || read.Record.Phase != operation.Intended {
		t.Fatal(read)
	}

	// A fresh start over nothing takes changes.
	empty := profile(t)
	s, _ = empty.process()
	_, err = s.Recover(background, service.RecoverCommand{Fresh: true})
	must(t, err)
	must(t, prepare(s, shared, one))
}

// A message may have left, or its result was not delivered: however often the
// app starts over it, the shared journal takes nothing and the file stays.
func TestAFreshStartStaysClosedOverWhatIsNotSettled(t *testing.T) {
	result := func(state operation.State, before bool) func(*testing.T, *service.Service) {
		return func(t *testing.T, s *service.Service) {
			t.Helper()
			if !before {
				must(t, intent(s, shared, one))
			}
			_, err := s.Retain(background, service.RetainCommand{
				ID: one, Result: operation.Result{State: state}, BeforeDispatch: before,
			})
			must(t, err)
		}
	}
	for name, reach := range map[string]func(*testing.T, *service.Service){
		"intended":                   func(t *testing.T, s *service.Service) { must(t, intent(s, shared, one)) },
		"completed":                  result(operation.Completed, false),
		"unknown":                    result(operation.OutcomeUnknown, false),
		"failed after the intent":    result(operation.FailedBeforeSubmit, false),
		"signed out after it":        result(operation.NotAuthenticated, false),
		"refused before the intent":  result(operation.FailedBeforeSubmit, true),
		"signed out before the Send": result(operation.NotAuthenticated, true),
	} {
		d := profile(t)
		first, _ := d.opened()
		must(t, prepare(first, shared, one))
		reach(t, first)
		before := d.file(shared)
		for range 2 {
			s, _ := d.process()
			got, err := s.Recover(background, service.RecoverCommand{Fresh: true})
			must(t, err)
			if got.Outstanding {
				t.Error(name, "delivered", got.Record)
			}
			for _, run := range []func() error{
				func() error { return prepare(s, shared, other) },
				func() error { return intent(s, shared, one) },
				func() error { return acknowledge(s, shared, one) },
			} {
				if err := run(); !errors.Is(err, service.ErrUnavailable) {
					t.Error(name, "open", err)
				}
			}
			if d.file(shared) != before {
				t.Error(name, "changed", d.file(shared))
			}
		}
	}
}

// What cannot be read is never taken for nothing.
func TestAFreshStartOverAnUnreadRecordLeavesTheJournalClosed(t *testing.T) {
	newer := `{"schema":2,"operationId":"` + one + `","kind":"readonly","phase":"delivery_acknowledged",` +
		`"createdAt":"2026-12-01T10:00:00.000Z","updatedAt":"2026-12-01T10:00:00.000Z","result":null}`
	for name, text := range map[string]string{"cut short": "{", "newer": newer} {
		d := profile(t)
		must(t, os.MkdirAll(filepath.Dir(d.path(shared)), 0o700))
		must(t, os.WriteFile(d.path(shared), []byte(text), 0o600))
		s, _ := d.process()
		if _, err := s.Recover(background, service.RecoverCommand{Fresh: true}); !errors.Is(err, service.ErrCorrupt) {
			t.Error(name, err)
		}
		if err := prepare(s, shared, other); !errors.Is(err, service.ErrUnavailable) || d.file(shared) != text {
			t.Error(name, "open", err)
		}
	}
}

func freshly(t *testing.T, d *disk) (*service.Service, *store) {
	t.Helper()
	s, kept := d.process()
	got, err := s.Recover(background, service.RecoverCommand{Fresh: true})
	must(t, err)
	if got.Outstanding || got.Record != (operation.Record{}) {
		t.Fatal("a fresh start delivers nothing", got)
	}
	return s, kept
}

// One whole operation: its preview, its one permit, its result and delivery.
func operated(t *testing.T, s *service.Service, id string) {
	t.Helper()
	must(t, prepare(s, shared, id))
	got, err := s.Intent(background, service.IntentCommand{ID: id})
	must(t, err)
	if !got.Granted {
		t.Fatal("not granted", got)
	}
	must(t, retain(s, shared, id))
	must(t, acknowledge(s, shared, id))
}

func TestAFreshStartAfterADeliveredOperationTakesTheNextOne(t *testing.T) {
	d := profile(t)
	first, _ := freshly(t, d)
	operated(t, first, one)
	delivered := d.file(shared)

	s, kept := freshly(t, d)
	if !slices.Equal(kept.calls, []string{"load"}) || d.file(shared) != delivered {
		t.Fatal("the start changed the record", kept.calls, d.file(shared))
	}
	// The delivered operation is never sent again.
	if err := intent(s, shared, one); !errors.Is(err, operation.ErrTransition) {
		t.Fatal(err)
	}
	operated(t, s, other)

	s, _ = freshly(t, d)
	must(t, prepare(s, shared, one))
}

// The app stops after each write of an operation, and twice starts over it.
func TestAFreshStartAfterEachWrite(t *testing.T) {
	steps := []func(*service.Service, operation.Journal, string) error{prepare, intent, retain, acknowledge}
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
			must(t, step(first, shared, one))
		}
		left := d.file(shared)

		s, _ := freshly(t, d)
		started := d.file(shared)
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
		if d.file(shared) != started {
			t.Fatal(name, "the second start changed the record")
		}
		if err := intent(s, shared, one); err == nil {
			t.Fatal(name, "sends again")
		}
		err := prepare(s, shared, other)
		if c.open {
			must(t, err)
		} else if !errors.Is(err, service.ErrUnavailable) || d.file(shared) != started {
			t.Fatal(name, "open", err)
		}
	}
}

// A preview that another process still shows is discarded, never sent: its owner
// is refused the permit.
func TestAFreshStartDiscardsAPreviewBeforeItCanBeSent(t *testing.T) {
	d := profile(t)
	first, _ := freshly(t, d)
	must(t, prepare(first, shared, one))
	second, _ := freshly(t, d)
	if err := intent(first, shared, one); !errors.Is(err, operation.ErrTransition) {
		t.Fatal(err)
	}
	must(t, prepare(second, shared, other))
	if err := intent(first, shared, one); !errors.Is(err, operation.ErrNotFound) {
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
		"fresh": {true, `"phase": "dispatch_intent"`, service.ErrUnavailable},
		// Any other start keeps the intent it now finds as an unknown result.
		"not fresh": {false, `"state": "outcome_unknown"`, operation.ErrActive},
	} {
		d := profile(t)
		first, _ := freshly(t, d)
		must(t, prepare(first, shared, one))
		second, kept := d.process()
		kept.read = func() { must(t, intent(first, shared, one)) }
		_, err := second.Recover(background, service.RecoverCommand{Fresh: c.fresh})
		must(t, err)
		if !strings.Contains(d.file(shared), c.phase) || !strings.Contains(d.file(shared), one) {
			t.Fatal(name, "the intent is gone", d.file(shared))
		}
		if err := prepare(second, shared, other); !errors.Is(err, c.next) {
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
			"cannot be used":  {err: client.ErrLeaseUnavailable},
			"lost on arrival": {verify: client.ErrLeaseLost},
		} {
			d := profile(t)
			first, _ := freshly(t, d)
			must(t, prepare(first, shared, one))
			before := d.file(shared)
			records, err := operationrepo.New(d.state)
			must(t, err)
			s, err := service.New(service.Dependencies{SaveObservation: savedObservation, Gate: gate.New(), Records: records, Lease: held, Clock: d.clock, Log: d.log})
			must(t, err)
			result, err := s.Recover(background, service.RecoverCommand{Fresh: fresh})
			if result != nil || !errors.Is(err, service.ErrExcluded) || failure.Of(err) != failure.Refused {
				t.Error(fresh, name, result, err)
			}
			if err := discard(s, shared, one); !errors.Is(err, service.ErrUnavailable) || d.file(shared) != before {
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
		save func(func() error, repo.OperationHold) error
		want error
		kind failure.Kind
	}{
		"not saved": {func(func() error, repo.OperationHold) error { return repo.ErrOperationUnsaved }, service.ErrUnavailable, failure.Refused},
		"unproven":  {landsUnknown, service.ErrUnconfirmed, failure.Unknown},
	} {
		d := profile(t)
		first, _ := freshly(t, d)
		must(t, prepare(first, shared, one))
		s, kept := d.process()
		kept.saved = c.save
		result, err := s.Recover(background, service.RecoverCommand{Fresh: true})
		if result != nil || !errors.Is(err, c.want) || failure.Of(err) != c.kind {
			t.Error(name, result, err)
		}
		kept.saved = nil
		if err := prepare(s, shared, other); !errors.Is(err, service.ErrUnavailable) {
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
		"unreadable": {false, func(s *store) { s.loaded = func() error { return repo.ErrOperationUnreadable } }, service.ErrUnavailable, failure.Refused},
		"unsafe":     {true, func(s *store) { s.loaded = func() error { return repo.ErrOperationUnsafe } }, service.ErrUnsafe, failure.Refused},
		"corrupt":    {false, func(s *store) { s.loaded = func() error { return repo.ErrOperationCorrupt } }, service.ErrCorrupt, failure.Refused},
		"unsaved": {false, func(s *store) {
			s.saved = func(func() error, repo.OperationHold) error { return repo.ErrOperationUnsaved }
		}, service.ErrUnavailable, failure.Refused},
		"unproven": {false, func(s *store) { s.saved = landsUnknown }, service.ErrUnconfirmed, failure.Unknown},
	} {
		d := profile(t)
		first, _ := d.opened()
		must(t, prepare(first, shared, one))
		must(t, intent(first, shared, one))
		s, kept := d.process()
		c.spoil(kept)
		result, err := s.Recover(background, service.RecoverCommand{Fresh: c.fresh})
		if result != nil || !errors.Is(err, c.want) || failure.Of(err) != c.kind {
			t.Error(name, result, err)
		}
		kept.loaded, kept.saved = nil, nil
		if err := retain(s, shared, one); !errors.Is(err, service.ErrUnavailable) {
			t.Error(name, "open", err)
		}
	}
}
