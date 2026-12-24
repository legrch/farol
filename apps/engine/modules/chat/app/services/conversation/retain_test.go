package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func finished(outcome conversation.Outcome, observed string) RetainCommand {
	return RetainCommand{OperationID: operation, Outcome: outcome, Routed: true, Address: &observed}
}

const second = "https://chatgpt.com/c/87654321-dcba"

func TestRetainKeepsWhatTheOutcomeAsksFor(t *testing.T) {
	ctx := context.Background()
	for _, row := range []struct {
		command RetainCommand
		want    RetainResult
		saved   string
		saves   int
	}{
		{finished("completed", second), RetainResult{told("retained")}, second, 1},
		{finished("outcome_unknown", second), RetainResult{told("retained")}, second, 1},
		{RetainCommand{OperationID: operation, Outcome: "completed", Routed: true}, RetainResult{told("review_required")}, "", 1},
		// Nothing was sent, so nothing is recorded.
		{finished("failed_before_submit", second), RetainResult{told("new")}, "none", 0},
		{finished("not_authenticated", second), RetainResult{told("new")}, "none", 0},
		{RetainCommand{OperationID: operation, Outcome: "completed"}, RetainResult{client.Known{State: "new", Continuity: "unavailable"}}, "none", 0},
	} {
		d := written(nil)
		service, _ := recovered(t, d)
		got, err := service.Retain(ctx, row.command)
		if err != nil || *got != row.want || d.saves != row.saves {
			t.Error(row.command.Outcome, got, err, d.saves)
		}
		saved := "none"
		if d.record != nil {
			saved = d.record.Address
		}
		if saved != row.saved {
			t.Error(row.command.Outcome, saved)
		}
		if row.saves > 0 && d.record.UpdatedAt != "2026-12-23T10:00:00.000Z" {
			t.Error(d.record.UpdatedAt)
		}
	}
}

// Two chats in turn: the record holds the last one, and the next start opens it.
func TestRetainReplacesTheEarlierChat(t *testing.T) {
	ctx := context.Background()
	d := written(stored())
	service, _ := recovered(t, d)
	if _, err := service.Retain(ctx, finished("completed", second)); err != nil {
		t.Fatal(err)
	}
	if _, got := recovered(t, d); got.Address != second {
		t.Error(got)
	}
}

// The app may stop between the send and the record: the next start then has the
// last proven address, and writes nothing on its own.
func TestARestartBetweenTheSendAndTheRecord(t *testing.T) {
	d := written(stored())
	recovered(t, d)
	if _, got := recovered(t, d); got != (RecoverResult{Known: told("retained"), Address: address}) || d.saves != 0 {
		t.Error(got, d.saves)
	}
}

// A write that may have happened is unknown, never done and never a refusal.
// The run then knows nothing and writes no more; the next start reads the disk.
func TestRetainAnUnprovenWrite(t *testing.T) {
	ctx := context.Background()
	for _, row := range []struct {
		answer repo.SavedConversationWrite
		want   error
		kind   failure.Kind
		next   string
	}{
		{repo.SavedConversationUnproven, ErrUnconfirmed, failure.Unknown, second},
		{repo.SavedConversationRefused, ErrUnavailable, failure.Refused, address},
	} {
		d := written(stored())
		service, _ := recovered(t, d)
		d.answer = row.answer
		got, err := service.Retain(ctx, finished("completed", second))
		if got != nil || !errors.Is(err, row.want) || failure.Of(err) != row.kind {
			t.Error(row.answer, got, err)
		}
		d.answer = repo.SavedConversationWritten
		after, err := service.Retain(ctx, finished("completed", second))
		if err != nil || *after != (RetainResult{told("unavailable")}) || d.saves != 1 {
			t.Error(row.answer, after, err, d.saves)
		}
		known, err := service.Recover(ctx, RecoverCommand{})
		if err != nil || *known != (RecoverResult{Known: told("unavailable")}) {
			t.Error(row.answer, known, err)
		}
		if _, next := recovered(t, d); next.Address != row.next {
			t.Error(row.answer, next)
		}
	}
}

// A record the next start would call corrupt is never written over a good one.
func TestRetainRefusesAnAddressTheNextStartWouldNotOpen(t *testing.T) {
	for _, observed := range []string{
		"not a url",
		"https://chatgpt.com/",
		"https://chatgpt.com/c/short",
		second + "?model=other",
		"https://chatgpt.com.example.org/c/87654321-dcba",
		"http://127.0.0.1:4100/chatgpt/c/87654321-dcba",
	} {
		d := written(stored())
		service, _ := recovered(t, d)
		got, err := service.Retain(context.Background(), finished("completed", observed))
		if got != nil || !errors.Is(err, ErrUnavailable) || failure.Of(err) != failure.Refused || d.saves != 0 {
			t.Error(observed, got, err, d.saves)
		}
		if _, next := recovered(t, d); next.Address != address {
			t.Error(observed, next)
		}
	}
}

// The end-to-end page the start named is canonical for a save too, and only it.
func TestRetainAnAddressOfTheNamedFixturePage(t *testing.T) {
	ctx := context.Background()
	const origin = "http://127.0.0.1:4100"
	for observed, saves := range map[string]int{
		origin + "/chatgpt/c/87654321-dcba":                1,
		"http://127.0.0.1:4101/chatgpt/c/87654321-dcba":    0,
		"http://127.0.0.1:4100.example/chatgpt/c/87654321": 0,
	} {
		d := written(nil)
		service := started(t, d)
		if _, err := service.Recover(ctx, RecoverCommand{FixtureOrigin: origin}); err != nil {
			t.Fatal(err)
		}
		if _, err := service.Retain(ctx, finished("completed", observed)); (err == nil) != (saves == 1) || d.saves != saves {
			t.Error(observed, err, d.saves)
		}
	}
}

// Before the start has read the record there is nothing to write over.
func TestRetainBeforeRecoverWritesNothing(t *testing.T) {
	d := written(stored())
	got, err := started(t, d).Retain(context.Background(), finished("completed", second))
	if err != nil || got.State != "unavailable" || d.saves != 0 {
		t.Error(got, err, d.saves)
	}
}
