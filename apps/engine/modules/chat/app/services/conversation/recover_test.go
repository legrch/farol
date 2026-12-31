package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	ledgerrules "github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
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

// What no run could use is set aside, once, and the start goes on without a
// record and says so: a file that holds none or is not private, and an address
// that is not canonical, one with a host outside ASCII included.
func TestRecoverSetsAsideWhatItCouldNeverUse(t *testing.T) {
	ctx := context.Background()
	other := func(address string) func(*disk) {
		return func(d *disk) { d.record.Address = address }
	}
	for name, spoil := range map[string]func(*disk){
		"damaged":         func(d *disk) { d.failure = repo.ErrSavedConversationCorrupt },
		"not private":     func(d *disk) { d.failure = repo.ErrSavedConversationUnsafe },
		"another script":  other("https://чатгпт.com/c/12345678"),
		"another host":    other("https://chatgpt.com.xn--p1ai/c/12345678"),
		"another service": other("https://example.com/elsewhere"),
	} {
		record := stored()
		d := written(record)
		spoil(d)
		service, got := recovered(t, d)
		if got != (RecoverResult{Known: told("new"), SetAside: true}) || d.asides != 1 || d.saves != 0 || d.kept != record {
			t.Error(name, got, d.asides, d.saves, d.kept)
		}
		// Asked again, once it is shown, the run keeps that it was.
		for range 2 {
			if again, err := service.Recover(ctx, RecoverCommand{}); err != nil || *again != got || d.asides != 1 || d.tellings != 1 {
				t.Error(name, again, err, d.asides, d.tellings)
			}
		}
		if _, next := recovered(t, d); next != (RecoverResult{Known: told("new")}) || d.asides != 1 {
			t.Error(name, "the next run", next, d.asides)
		}
	}
}

// A run that ended before the owner was told leaves it to the next one, which
// may have a record again by then.
func TestRecoverSaysWhatNobodyWasTold(t *testing.T) {
	ctx := context.Background()
	d := written(stored())
	d.untold = true
	service, got := recovered(t, d)
	if got != (RecoverResult{Known: told("retained"), Address: address, SetAside: true}) || d.asides != 0 || d.tellings != 0 {
		t.Fatal(got, d.asides, d.tellings)
	}
	// What could not be kept as told is kept at the next asking.
	d.answer = repo.SavedConversationRefused
	if again, err := service.Recover(ctx, RecoverCommand{}); err != nil || *again != got || !d.untold {
		t.Fatal(again, err, d.untold)
	}
	d.answer = repo.SavedConversationWritten
	if _, err := service.Recover(ctx, RecoverCommand{}); err != nil || d.untold || d.tellings != 2 {
		t.Fatal(err, d.untold, d.tellings)
	}
	// An unproven acknowledgment may have moved the file already.
	d = written(stored())
	d.untold = true
	service, _ = recovered(t, d)
	d.answer = repo.SavedConversationUnproven
	for range 2 {
		if _, err := service.Recover(ctx, RecoverCommand{}); err != nil || d.tellings != 1 {
			t.Fatal("repeated an unproven acknowledgment", err, d.tellings)
		}
	}
	d = written(stored())
	d.unlisted = errors.New("input/output error")
	if _, got := recovered(t, d); got != (RecoverResult{Known: told("retained"), Address: address}) {
		t.Error("a listing that failed closed the start", got)
	}
}

// A start that fails after it set the record aside has moved the file, and no
// answer has said so: the first repeat says it, and only one after that keeps it
// as told.
func TestRecoverThatFailsAfterSettingAside(t *testing.T) {
	ctx := context.Background()
	d := written(stored())
	d.failure = repo.ErrSavedConversationCorrupt
	d.shared.unread = errors.New("input/output error")
	service := started(t, d)
	if got, err := service.Recover(ctx, RecoverCommand{}); got != nil || !errors.Is(err, ErrUnavailable) || d.asides != 1 {
		t.Fatal(got, err, d.asides)
	}
	again, err := service.Recover(ctx, RecoverCommand{})
	if err != nil || !again.SetAside || d.tellings != 0 || !d.untold {
		t.Fatal(again, err, d.tellings)
	}
	if _, err := service.Recover(ctx, RecoverCommand{}); err != nil || d.tellings != 1 || d.untold {
		t.Fatal(err, d.tellings)
	}
}

// What was set aside settles nothing: a message that may have left stays one to
// review.
func TestRecoverKeepsForReviewWhatASetAsideRecordHid(t *testing.T) {
	d := written(stored())
	d.failure = repo.ErrSavedConversationCorrupt
	d.shared = shared(ledgerrules.Intended, "")
	_, got := recovered(t, d)
	if got != (RecoverResult{Known: told("review_required"), SetAside: true}) ||
		d.record == nil || d.record.State != conversation.RecordUnresolved || d.record.OperationID != operation {
		t.Error(got, d.record)
	}
}

// A file that could not be set aside, and one that only could not be read just
// now, stays: the profile knows nothing of it.
func TestRecoverWhereNothingIsSetAside(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		failure error
		answer  repo.SavedConversationWrite
		want    error
		asides  int
	}{
		"the disk":           {errors.New("input/output error"), repo.SavedConversationWritten, ErrUnavailable, 0},
		"damaged, stays":     {repo.ErrSavedConversationCorrupt, repo.SavedConversationRefused, errCorrupt, 1},
		"not private, stays": {repo.ErrSavedConversationUnsafe, repo.SavedConversationRefused, errUnsafe, 1},
		"not proven":         {repo.ErrSavedConversationCorrupt, repo.SavedConversationUnproven, errUnconfirmed, 1},
	} {
		d := written(stored())
		d.failure, d.answer = row.failure, row.answer
		service := started(t, d)
		got, err := service.Recover(ctx, RecoverCommand{})
		if got != nil || !errors.Is(err, row.want) || d.asides != row.asides || d.saves != 0 {
			t.Error(name, got, err, d.asides, d.saves)
		}
		if after, err := service.Recover(ctx, RecoverCommand{}); err != nil || *after != (RecoverResult{Known: told("unavailable")}) {
			t.Error(name, after, err)
		}
		if removed, err := service.Remove(ctx, RemoveCommand{}); removed != nil || !errors.Is(err, ErrUnavailable) || d.saves != 0 {
			t.Error(name, removed, err, d.saves)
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
	if got, err := started(t, written(record)).Recover(context.Background(), RecoverCommand{}); err != nil || !got.SetAside || got.Address != "" {
		t.Error("opened without its origin", got, err)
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
		"unproven":      {func(d *disk) { d.answer = repo.SavedConversationUnproven }, errUnconfirmed, 1},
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

// A record that is corrupt or unreadable and stays where it is, as one that
// could not be set aside does, is not one that is absent: the start says why,
// and the run neither reads it again nor writes over it.
func TestAnUnreadRecordIsNotAbsent(t *testing.T) {
	for _, row := range []struct {
		cause, want error
		code        string
	}{
		{repo.ErrSavedConversationCorrupt, errCorrupt, "CHATGPT_CONVERSATION_STATE_CORRUPT"},
		{repo.ErrSavedConversationUnsafe, errUnsafe, "CHATGPT_CONVERSATION_STATE_UNSAFE"},
		{errors.New("disk"), ErrUnavailable, "CHATGPT_CONVERSATION_STATE_FAILED"},
	} {
		d := written(stored())
		d.failure, d.answer = row.cause, repo.SavedConversationRefused
		service := started(t, d)
		ctx := context.Background()
		_, err := service.Recover(ctx, RecoverCommand{})
		if !errors.Is(err, row.want) || err.Error() != row.code || failure.Of(err) != failure.Refused {
			t.Error(row.cause, err)
		}
		d.failure = nil
		again, err := service.Recover(ctx, RecoverCommand{})
		if err != nil || *again != (RecoverResult{Known: told("unavailable")}) || d.loads != 1 {
			t.Error(row.cause, again, err, d.loads)
		}
		kept, err := service.Retain(ctx, finished("completed", address))
		if err != nil || *kept != (RetainResult{told("unavailable")}) {
			t.Error(row.cause, kept, err)
		}
		if removed, err := service.Remove(ctx, RemoveCommand{}); removed != nil || !errors.Is(err, ErrUnavailable) {
			t.Error(row.cause, removed, err)
		}
		if d.saves != 0 || d.record == nil {
			t.Error(row.cause, "the file was touched", d.saves)
		}
	}
}
