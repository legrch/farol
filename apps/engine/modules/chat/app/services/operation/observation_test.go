package operation_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func retainedTask(t *testing.T) *disk {
	t.Helper()
	d := profile(t)
	s, _ := d.opened()
	must(t, prepare(s, one))
	must(t, intent(s, one))
	must(t, retain(s, one))
	return d
}

func TestLegacyAnswerKeepsItsTimeThroughRecoveryAndAcknowledgement(t *testing.T) {
	d := profile(t)
	answered := d.clock.at.Add(time.Minute)
	signedOut := peer.Observation{State: "not_authenticated", Updated: answered.Add(time.Minute)}
	latest := signedOut
	calls := 0
	d.save = func(_ context.Context, seen peer.Observation) error {
		calls++
		if seen.Updated.After(latest.Updated) {
			latest = seen
		}
		if seen.State != "completed" || !seen.Updated.Equal(answered) {
			t.Errorf("changed answer evidence: %+v", seen)
		}
		return nil
	}
	s, kept := d.process()
	legacy := operation.Record{
		ID: one, Kind: operation.Readonly, Phase: operation.Intended, Created: d.clock.at, Updated: answered,
		HasResult: true, Result: operation.Result{State: operation.Completed},
	}
	must(t, kept.Save(background, legacy, nil))
	d.clock.at = signedOut.Updated.Add(time.Minute)
	got, err := s.Recover(background, service.RecoverCommand{})
	must(t, err)
	if !got.Outstanding || got.Record.Phase != operation.Retained || calls != 1 || latest != signedOut {
		t.Fatal(got, calls, latest)
	}
	must(t, acknowledge(s, one))
	if calls != 2 || latest != signedOut {
		t.Fatal(calls, latest)
	}
}

func TestRecoveryKeepsDeliveryAndAckWaitsForProof(t *testing.T) {
	for _, test := range []struct {
		name  string
		err   error
		kind  failure.Kind
		code  string
		calls int
	}{
		{"refused", failure.New(failure.Refused, "SETTINGS_NOT_SAVED"), failure.Refused, "SETTINGS_NOT_SAVED", 2},
		{"lost", errors.New("lost"), failure.Unknown, "SETTINGS_WRITE_FAILED", 1},
		{"unknown", failure.New(failure.Unknown, "SETTINGS_WRITE_FAILED"), failure.Unknown, "SETTINGS_WRITE_FAILED", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := retainedTask(t)
			var s *service.Service
			calls := 0
			d.save = func(ctx context.Context, seen peer.Observation) error {
				calls++
				// Reentry would deadlock under the ledger gate.
				held, err := s.Read(ctx, service.ReadQuery{})
				must(t, err)
				if held.Record.Phase != operation.Retained || seen.State != "completed" || seen.Partition != "partition" || !seen.Updated.Equal(held.Record.Updated) {
					t.Fatal(held, seen)
				}
				return test.err
			}
			s, _ = d.process()
			got, err := s.Recover(background, service.RecoverCommand{Partition: "partition"})
			must(t, err)
			if got.ObservationUnknown != (test.kind == failure.Unknown) || !got.Outstanding || got.Record.ID != one || calls != 1 {
				t.Fatal(got, calls)
			}
			err = acknowledge(s, one)
			var f *failure.Error
			if !errors.As(err, &f) || f.Kind() != test.kind || f.Code() != test.code || calls != test.calls {
				t.Fatal(err, calls)
			}
			held, err := s.Read(background, service.ReadQuery{})
			must(t, err)
			if held.Record != got.Record {
				t.Fatal(held)
			}
		})
	}
}

func TestInterruptedIntentDoesNotRetryAnUnknownSave(t *testing.T) {
	d := profile(t)
	first, _ := d.opened()
	must(t, prepare(first, one))
	must(t, intent(first, one))
	d.clock.at = d.clock.at.Add(1234567 * time.Nanosecond).In(time.FixedZone("local", 3600))
	lost := failure.New(failure.Unknown, "SETTINGS_WRITE_FAILED")
	calls := 0
	d.save = func(context.Context, peer.Observation) error {
		calls++
		if calls == 1 {
			return lost
		}
		return nil
	}
	s, _ := d.process()
	got, err := s.Recover(background, service.RecoverCommand{})
	must(t, err)
	if !got.Outstanding || !got.ObservationUnknown || got.Record.Result.State != operation.OutcomeUnknown {
		t.Fatal(got)
	}
	before := d.file()
	if err := acknowledge(s, one); err != lost || calls != 1 || d.file() != before {
		t.Fatal(err, calls, d.file())
	}
}

func TestRecoveryWithoutAResultLeavesSetupAlone(t *testing.T) {
	data, err := os.ReadFile("../../../../../../../tests/fixtures/chatgpt-task-journal.json")
	must(t, err)
	var cases struct {
		Reading []struct{ Name, Content string }
	}
	must(t, json.Unmarshal(data, &cases))
	for _, c := range cases.Reading {
		if c.Name != "a retained phase with no result" {
			continue
		}
		d := retainedTask(t)
		must(t, os.WriteFile(d.path(), []byte(c.Content), 0o600))
		d.save = func(context.Context, peer.Observation) error {
			t.Fatal("no page evidence to save")
			return nil
		}
		s, _ := d.process()
		got, err := s.Recover(background, service.RecoverCommand{})
		must(t, err)
		if !got.Outstanding || got.Record.HasResult || got.Record.ID != one || d.file() != c.Content {
			t.Fatal(got)
		}
		return
	}
	t.Fatal("missing retained journal fixture")
}

func TestRecoveryRechecksDeliveryAfterTheSave(t *testing.T) {
	for _, replace := range []bool{false, true} {
		d := retainedTask(t)
		var s *service.Service
		d.save = func(ctx context.Context, _ peer.Observation) error {
			_, err := s.Dismiss(ctx, service.DismissCommand{})
			must(t, err)
			if replace {
				must(t, prepare(s, other))
				must(t, intent(s, other))
				must(t, retain(s, other))
				return failure.New(failure.Unknown, "SETTINGS_WRITE_FAILED")
			}
			return nil
		}
		s, _ = d.process()
		got, err := s.Recover(background, service.RecoverCommand{})
		must(t, err)
		if got.Outstanding || got.Record != (operation.Record{}) || got.ObservationUnknown != replace {
			t.Error(replace, got)
		}
	}
}

func TestRecoveryClosesTheJournalWhenItCannotRecheckTheResult(t *testing.T) {
	d := retainedTask(t)
	var kept *store
	d.save = func(context.Context, peer.Observation) error {
		kept.loaded = func() error { return repo.ErrOperationUnreadable }
		return nil
	}
	s, kept := d.process()
	got, err := s.Recover(background, service.RecoverCommand{})
	if got != nil || !errors.Is(err, service.ErrUnconfirmed) {
		t.Fatal(got, err)
	}
	kept.loaded = nil
	if err := acknowledge(s, one); !errors.Is(err, service.ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestCrashBetweenSaveAndDelivery(t *testing.T) {
	d := retainedTask(t)
	var seen []peer.Observation
	d.save = func(_ context.Context, value peer.Observation) error { seen = append(seen, value); return nil }
	s, kept := d.opened()
	kept.saved = func(func() error, repo.OperationHold) error { return repo.ErrOperationUnsaved }
	if acknowledge(s, one) == nil {
		t.Fatal("journal write succeeded")
	}
	s, _ = d.opened()
	must(t, acknowledge(s, one))
	must(t, acknowledge(s, one))
	if len(seen) != 4 {
		t.Fatal(seen)
	}
	for _, v := range seen {
		if v != seen[0] {
			t.Fatal(seen)
		}
	}
}

func TestAWrongKeyDoesNotPublish(t *testing.T) {
	d := profile(t)
	d.save = func(context.Context, peer.Observation) error { t.Fatal("unexpected observation"); return nil }
	s, _ := d.opened()
	must(t, prepare(s, other))
	must(t, intent(s, other))
	must(t, retain(s, other))
	if !errors.Is(acknowledge(s, one), operation.ErrNotFound) {
		t.Fatal("another id")
	}
}

func TestAReplacementDuringTheSaveIsNotDelivered(t *testing.T) {
	d := retainedTask(t)
	var s *service.Service
	replace := false
	d.save = func(ctx context.Context, _ peer.Observation) error {
		if replace {
			_, err := s.Dismiss(ctx, service.DismissCommand{})
			must(t, err)
			must(t, prepare(s, other))
			must(t, intent(s, other))
			must(t, retain(s, other))
		}
		return nil
	}
	s, _ = d.opened()
	replace = true
	if err := acknowledge(s, one); !errors.Is(err, operation.ErrNotFound) {
		t.Fatal(err)
	}
	held, err := s.Read(background, service.ReadQuery{})
	must(t, err)
	if held.Record.ID != other || held.Record.Phase != operation.Retained {
		t.Fatal(held)
	}
}

func TestRefusalAtStartupCanBeSettledByDelivery(t *testing.T) {
	d := retainedTask(t)
	calls := 0
	d.save = func(context.Context, peer.Observation) error {
		calls++
		if calls == 1 {
			return failure.New(failure.Refused, "SETTINGS_NOT_SAVED")
		}
		return nil
	}
	s, _ := d.opened()
	must(t, acknowledge(s, one))
	if calls != 2 {
		t.Fatal(calls)
	}
	got, err := s.Read(background, service.ReadQuery{})
	must(t, err)
	if got.Record.Phase != operation.Acknowledged {
		t.Fatal(got.Record)
	}
}
