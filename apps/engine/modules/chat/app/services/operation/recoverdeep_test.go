package operation_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/lease"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
)

func TestRecoverDeepLeavesTheAcknowledgedAndListsTheRest(t *testing.T) {
	d := profile(t)
	first, _ := d.opened()
	ids := []string{
		"00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002",
		"00000000-0000-4000-8000-000000000003", "00000000-0000-4000-8000-000000000004",
	}
	journals := make([]operation.Journal, len(ids))
	for i, id := range ids {
		journals[i] = operation.Journal{Attempt: id}
		must(t, prepare(first, journals[i], id))
	}
	// Prepared, intended, retained and acknowledged.
	for i := 1; i < 4; i++ {
		must(t, intent(first, journals[i], ids[i]))
	}
	for i := 2; i < 4; i++ {
		must(t, retain(first, journals[i], ids[i]))
	}
	must(t, acknowledge(first, journals[3], ids[3]))

	s, kept := d.process()
	result, err := s.RecoverDeep(background, service.RecoverDeepCommand{})
	must(t, err)
	if len(result.Outstanding) != 2 || result.Outstanding[0].ID != ids[1] || result.Outstanding[1].ID != ids[2] ||
		result.Outstanding[0].Result.State != operation.OutcomeUnknown || result.Outstanding[1].Result.State != operation.Completed {
		t.Fatal(result.Outstanding)
	}
	if !slices.Equal(kept.calls, []string{"history", "load", "save", "load", "save"}) {
		t.Fatal(kept.calls)
	}
	if !strings.Contains(d.file(journals[0]), "delivery_acknowledged") {
		t.Fatal(d.file(journals[0]))
	}
}

// The work of a start must not grow with what is already retained: one hold of
// the lease for the whole pass, a write only for an attempt that changes.
func TestADeepRecoveryOfManyAttemptsTakesOneLeaseAndWritesOnlyWhatChanges(t *testing.T) {
	for name, c := range map[string]struct {
		// open is how many of the attempts are intended; the rest are retained.
		open, leases, saves int
	}{
		"all retained":  {0, 0, 0},
		"two to change": {2, 1, 2},
		"all to change": {256, 1, 256},
	} {
		d := profile(t)
		records, err := operationrepo.New(d.state)
		must(t, err)
		for i := range 256 {
			id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
			record := operation.Record{
				ID: id, Kind: operation.Readonly, Phase: operation.Intended,
				Created: d.clock.at, Updated: d.clock.at,
			}
			if i >= c.open {
				record.Phase, record.HasResult = operation.Retained, true
				record.Result = operation.Result{State: operation.Completed}
			}
			must(t, records.Save(background, operation.Journal{Attempt: id}, record, nil))
		}
		admission, err := lease.NewAdmission(d.state, "test-build")
		must(t, err)
		counted := &leases{Lease: admission}
		kept := &store{Operations: records}
		s, err := service.New(service.Dependencies{SaveObservation: savedObservation, Gate: gate.New(), Records: kept, Lease: counted, Clock: d.clock, Log: d.log})
		must(t, err)

		result, err := s.RecoverDeep(background, service.RecoverDeepCommand{})
		must(t, err)
		saves, persists := 0, 0
		for _, call := range kept.calls {
			switch call {
			case "save":
				saves++
			case "persist":
				persists++
			}
		}
		if len(result.Outstanding) != 256 || counted.taken != c.leases || saves != c.saves || persists != 0 {
			t.Error(name, len(result.Outstanding), counted.taken, saves, persists)
		}
	}
}

// leases counts the holds taken of the real lease.
type leases struct {
	client.Lease
	taken int
}

func (l *leases) Acquire(ctx context.Context) (client.Hold, bool, error) {
	l.taken++
	return l.Lease.Acquire(ctx)
}

func TestADeepRecoveryThatFailsLeavesTheJournalsClosed(t *testing.T) {
	d := profile(t)
	first, _ := d.opened()
	must(t, prepare(first, deep, one))

	s, _ := d.process()
	hold := promotion(t, d)
	if _, err := s.RecoverDeep(background, service.RecoverDeepCommand{}); !errors.Is(err, service.ErrExcluded) {
		t.Fatal(err)
	}
	must(t, hold.Release())
	if err := discard(s, deep, one); !errors.Is(err, service.ErrUnavailable) {
		t.Fatal(err)
	}

	must(t, os.WriteFile(d.path(operation.Journal{Attempt: other}), []byte("{}"), 0o600))
	s, _ = d.process()
	if _, err := s.RecoverDeep(background, service.RecoverDeepCommand{}); !errors.Is(err, service.ErrRecovery) {
		t.Fatal(err)
	}
	if err := discard(s, deep, one); !errors.Is(err, service.ErrUnavailable) {
		t.Fatal(err)
	}
}

// A refusal says that nothing was written. Once one attempt was changed, a later
// one that fails leaves the recovery unproven.
func TestADeepRecoveryThatFailsAfterAWriteIsUnproven(t *testing.T) {
	first, later := operation.Journal{Attempt: one}, operation.Journal{Attempt: other}
	broken := repo.ErrOperationUnsaved
	for name, c := range map[string]struct {
		// written says that the first attempt is one that recovery changes.
		written bool
		want    error
		kind    failure.Kind
	}{
		"after a write":   {true, service.ErrUnconfirmed, failure.Unknown},
		"nothing written": {false, service.ErrUnavailable, failure.Refused},
	} {
		d := profile(t)
		setup, _ := d.opened()
		for _, journal := range []operation.Journal{first, later} {
			must(t, prepare(setup, journal, journal.Attempt))
		}
		if !c.written {
			must(t, intent(setup, first, one))
			must(t, retain(setup, first, one))
		}
		s, kept := d.process()
		saves := 0
		kept.saved = func(write func() error, _ repo.OperationHold) error {
			if saves++; c.written && saves == 1 {
				return write()
			}
			return broken
		}
		result, err := s.RecoverDeep(background, service.RecoverDeepCommand{})
		if result != nil || !errors.Is(err, c.want) || failure.Of(err) != c.kind {
			t.Error(name, result, err)
		}
		if got := strings.Contains(d.file(first), "delivery_acknowledged"); got != c.written {
			t.Error(name, d.file(first))
		}
		if err := discard(s, later, other); !errors.Is(err, service.ErrUnavailable) {
			t.Error(name, "open", err)
		}
	}
}
