package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/domain/conversation"
	ledgerrules "github.com/legrch/farol/modules/chat/domain/operation"
)

func recovered(t *testing.T, d *disk) (*Service, RecoverResult) {
	t.Helper()
	service := started(t, d)
	got, err := service.Recover(context.Background(), RecoverCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return service, *got
}

func TestRecoverShowsWhatIsStored(t *testing.T) {
	unresolved := &conversation.Record{State: conversation.RecordUnresolved, OperationID: operation}
	for _, row := range []struct {
		record *conversation.Record
		want   RecoverResult
	}{
		{nil, RecoverResult{Known: told("new")}},
		{stored(), RecoverResult{Known: told("retained"), Address: address}},
		{unresolved, RecoverResult{Known: told("review_required")}},
	} {
		d := written(row.record)
		if _, got := recovered(t, d); got != row.want || d.saves != 0 {
			t.Error(row.want, got, d.saves)
		}
	}
}

// An address that is not canonical, one with a host outside ASCII included, is
// reported as unavailable and stays on disk.
func TestRecoverRefusesAnAddressThatIsNotCanonical(t *testing.T) {
	for _, other := range []string{
		"https://чатгпт.com/c/12345678",
		"https://chatgpt.com.xn--p1ai/c/12345678",
		"https://example.com/elsewhere",
	} {
		record := stored()
		record.Address = other
		d := written(record)
		service := started(t, d)
		got, err := service.Recover(context.Background(), RecoverCommand{})
		if got != nil || !errors.Is(err, ErrCorrupt) {
			t.Error(other, got, err)
		}
		if removed, err := service.Remove(context.Background(), RemoveCommand{}); removed != nil || !errors.Is(err, ErrUnavailable) {
			t.Error(other, removed, err)
		}
		if d.saves != 0 || d.record != record {
			t.Error(other, "the file was touched")
		}
	}
}

func TestRecoverOpensTheFixtureOnlyWithItsOrigin(t *testing.T) {
	record := stored()
	record.Address = "http://127.0.0.1:4173/chatgpt/c/12345678"
	got, err := started(t, written(record)).Recover(context.Background(), RecoverCommand{FixtureOrigin: "http://127.0.0.1:4173"})
	if err != nil || got.Address != record.Address {
		t.Error(got, err)
	}
	if _, err := started(t, written(record)).Recover(context.Background(), RecoverCommand{}); !errors.Is(err, ErrCorrupt) {
		t.Error(err)
	}
}

const earlier = "1a2b3c4d-5e6f-4a1b-8c2d-9e0f1a2b3c4d"

func shared(phase ledgerrules.Phase, state ledgerrules.State) ledger {
	held := ledgerrules.Record{ID: operation, Kind: ledgerrules.Readonly, Phase: phase}
	if state != "" {
		held.Result, held.HasResult = ledgerrules.Result{State: state}, true
	}
	return ledger{held: held, found: phase != ""}
}

// Every record beside every shared operation. The record is saved unresolved
// only where a message may have left that nobody took delivery of and the record
// names another operation or none; the next start then asks for a review and
// writes no more.
func TestRecoverKeepsForReviewWhatTheRecordMissed(t *testing.T) {
	of := func(state conversation.RecordKind, id string) *conversation.Record {
		record := &conversation.Record{State: state, OperationID: id, UpdatedAt: "2026-12-22T10:00:00.000Z"}
		if state == conversation.RecordRetained {
			record.Address = address
		}
		return record
	}
	records := map[string]*conversation.Record{
		"none":               nil,
		"retained same":      of(conversation.RecordRetained, operation),
		"retained earlier":   of(conversation.RecordRetained, earlier),
		"unresolved same":    of(conversation.RecordUnresolved, operation),
		"unresolved earlier": of(conversation.RecordUnresolved, earlier),
	}
	operations := map[string]struct {
		ledger    ledger
		unsettled bool
	}{
		"none":               {ledger{}, false},
		"prepared":           {shared(ledgerrules.Prepared, ""), false},
		"intended":           {shared(ledgerrules.Intended, ""), true},
		"completed":          {shared(ledgerrules.Retained, ledgerrules.Completed), true},
		"unknown":            {shared(ledgerrules.Retained, ledgerrules.OutcomeUnknown), true},
		"failed before send": {shared(ledgerrules.Retained, ledgerrules.FailedBeforeSubmit), false},
		"signed out":         {shared(ledgerrules.Retained, ledgerrules.NotAuthenticated), false},
		"acknowledged":       {shared(ledgerrules.Acknowledged, ledgerrules.Completed), false},
		"discarded":          {shared(ledgerrules.Acknowledged, ""), false},
	}
	for kept, record := range records {
		for held, row := range operations {
			missed := row.unsettled && (record == nil || record.OperationID != operation)
			d := written(record)
			d.shared = row.ledger
			service, got := recovered(t, d)
			if !missed {
				want := conversation.Recover(record, "")
				if d.saves != 0 || got.State != want.State() || got.Address != want.Address() {
					t.Error(kept, held, got, d.saves)
				}
				continue
			}
			if got != (RecoverResult{Known: told("review_required")}) || d.saves != 1 ||
				*d.record != (conversation.Record{State: conversation.RecordUnresolved, OperationID: operation, UpdatedAt: "2026-12-23T10:00:00.000Z"}) {
				t.Error(kept, held, got, d.saves, d.record)
			}
			// The same run and the next one write no more.
			if _, err := service.Recover(context.Background(), RecoverCommand{}); err != nil {
				t.Error(err)
			}
			if _, again := recovered(t, d); again != got || d.saves != 1 {
				t.Error(kept, held, again, d.saves)
			}
		}
	}
}

// What cannot be compared or kept leaves the profile knowing nothing.
func TestRecoverWhenTheMissedOperationCannotBeKept(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		arrange func(*disk)
		want    error
		saves   int
	}{
		"ledger unread": {func(d *disk) { d.shared.unread = errors.New("corrupt") }, ErrUnavailable, 0},
		"refused":       {func(d *disk) { d.answer = repo.SavedConversationRefused }, ErrUnavailable, 1},
		"unproven":      {func(d *disk) { d.answer = repo.SavedConversationUnproven }, ErrUnconfirmed, 1},
	} {
		d := written(stored())
		d.shared = shared(ledgerrules.Intended, "")
		d.shared.held.ID = earlier
		row.arrange(d)
		service := started(t, d)
		got, err := service.Recover(ctx, RecoverCommand{})
		if got != nil || !errors.Is(err, row.want) || d.saves != row.saves {
			t.Error(name, got, err, d.saves)
		}
		after, err := service.Recover(ctx, RecoverCommand{})
		if err != nil || *after != (RecoverResult{Known: told("unavailable")}) || d.saves != row.saves {
			t.Error(name, after, err)
		}
	}
}
