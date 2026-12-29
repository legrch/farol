package operation_test

import (
	"context"
	"errors"
	"testing"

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
	must(t, prepare(s, shared, one))
	must(t, intent(s, shared, one))
	must(t, retain(s, shared, one))
	return d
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
			err = acknowledge(s, shared, one)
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

func TestCrashBetweenSaveAndDelivery(t *testing.T) {
	d := retainedTask(t)
	var seen []peer.Observation
	d.save = func(_ context.Context, value peer.Observation) error { seen = append(seen, value); return nil }
	s, kept := d.opened()
	kept.saved = func(func() error, repo.OperationHold) error { return repo.ErrOperationUnsaved }
	if acknowledge(s, shared, one) == nil {
		t.Fatal("journal write succeeded")
	}
	s, _ = d.opened()
	must(t, acknowledge(s, shared, one))
	must(t, acknowledge(s, shared, one))
	if len(seen) != 4 {
		t.Fatal(seen)
	}
	for _, v := range seen {
		if v != seen[0] {
			t.Fatal(seen)
		}
	}
}

func TestDeepTestAndWrongKeyDoNotPublish(t *testing.T) {
	d := profile(t)
	d.save = func(context.Context, peer.Observation) error { t.Fatal("unexpected observation"); return nil }
	s, _ := d.opened()
	must(t, prepare(s, deep, one))
	must(t, intent(s, deep, one))
	must(t, retain(s, deep, one))
	must(t, acknowledge(s, deep, one))
	must(t, prepare(s, shared, other))
	must(t, intent(s, shared, other))
	must(t, retain(s, shared, other))
	if !errors.Is(acknowledge(s, shared, one), operation.ErrNotFound) {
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
			must(t, prepare(s, shared, other))
			must(t, intent(s, shared, other))
			must(t, retain(s, shared, other))
		}
		return nil
	}
	s, _ = d.opened()
	replace = true
	if err := acknowledge(s, shared, one); !errors.Is(err, operation.ErrNotFound) {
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
	must(t, acknowledge(s, shared, one))
	if calls != 2 {
		t.Fatal(calls)
	}
	got, err := s.Read(background, service.ReadQuery{})
	must(t, err)
	if got.Record.Phase != operation.Acknowledged {
		t.Fatal(got.Record)
	}
}
