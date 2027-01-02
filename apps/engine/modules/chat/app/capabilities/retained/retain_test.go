package retained

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// finishing is one finished task: how it ended and what its page gave.
type finishing struct {
	outcome conversation.Outcome
	page    conversation.Shown
}

func finished(outcome conversation.Outcome, observed string) finishing {
	return finishing{outcome, conversation.Shown{
		Routed:  true,
		Address: &observed,
	}}
}

func retain(service *Capability, task finishing) (conversation.Known, error) {
	return service.Retain(context.Background(), capabilityport.RetainConversationParams{
		ID:      action,
		Outcome: task.outcome,
		Page:    task.page,
	})
}

const second = "https://chatgpt.com/c/87654321-dcba"

func TestRetainKeepsWhatTheOutcomeAsksFor(t *testing.T) {
	for _, row := range []struct {
		command finishing
		want    conversation.Known
		saved   string
		saves   int
	}{
		{finished("completed", second), told("retained"), second, 1},
		{finished("outcome_unknown", second), told("retained"), second, 1},
		{finishing{"completed", conversation.Shown{Routed: true}}, told("review_required"), "", 1},
		// Nothing was sent, so nothing is recorded.
		{finished("failed_before_submit", second), told("new"), "none", 0},
		{finished("not_authenticated", second), told("new"), "none", 0},
		{finishing{outcome: "completed"}, conversation.Known{
			State:      "new",
			Continuity: "unavailable",
		}, "none", 0},
	} {
		d := written(nil)
		service, _ := recovered(t, d)
		got, err := retain(service, row.command)
		if err != nil || got != row.want || d.saves != row.saves {
			t.Error(row.command.outcome, got, err, d.saves)
		}
		saved := "none"
		if d.record != nil {
			saved = d.record.Address
		}
		if saved != row.saved {
			t.Error(row.command.outcome, saved)
		}
		if row.saves > 0 && d.record.UpdatedAt != "2026-12-23T10:00:00.000Z" {
			t.Error(d.record.UpdatedAt)
		}
	}
}

// Two chats in turn: the record holds the last one, and the next start opens it.
func TestRetainReplacesTheEarlierChat(t *testing.T) {
	d := written(stored())
	service, _ := recovered(t, d)
	if _, err := retain(service, finished("completed", second)); err != nil {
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
	if _, got := recovered(t, d); got != (capabilityport.SavedRecovery{
		Known:   told("retained"),
		Address: address,
	}) || d.saves != 0 {
		t.Error(got, d.saves)
	}
}

// A write that may have happened is unknown, never done and never a refusal.
// The run then knows nothing and writes no more; the next start reads the disk.
func TestRetainAnUnprovenWrite(t *testing.T) {
	ctx := context.Background()
	for _, row := range []struct {
		answer repoport.SavedConversationWrite
		want   error
		kind   failure.Kind
		next   string
	}{
		{repoport.SavedConversationUnproven, errUnconfirmed, failure.Unknown, second},
		{repoport.SavedConversationRefused, ErrUnavailable, failure.Refused, address},
	} {
		d := written(stored())
		service, _ := recovered(t, d)
		d.answer = row.answer
		got, err := retain(service, finished("completed", second))
		if got != (conversation.Known{}) || !errors.Is(err, row.want) || failure.Of(err) != row.kind {
			t.Error(row.answer, got, err)
		}
		d.answer = repoport.SavedConversationWritten
		after, err := retain(service, finished("completed", second))
		if err != nil || after != told("unavailable") || d.saves != 1 {
			t.Error(row.answer, after, err, d.saves)
		}
		known, err := service.Recover(ctx, "")
		if err != nil || *known != (capabilityport.SavedRecovery{Known: told("unavailable")}) {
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
		second + " ",
		second + "\n",
		"https://chatgpt.com.example.org/c/87654321-dcba",
		"http://127.0.0.1:4100/chatgpt/c/87654321-dcba",
	} {
		d := written(stored())
		service, _ := recovered(t, d)
		got, err := retain(service, finished("completed", observed))
		if got != (conversation.Known{}) || !errors.Is(err, ErrUnavailable) || failure.Of(err) != failure.Refused || d.saves != 0 {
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
		if _, err := service.Recover(ctx, origin); err != nil {
			t.Fatal(err)
		}
		if _, err := retain(service, finished("completed", observed)); (err == nil) != (saves == 1) || d.saves != saves {
			t.Error(observed, err, d.saves)
		}
	}
}

// Before the start has read the record there is nothing to write over.
func TestRetainBeforeRecoverWritesNothing(t *testing.T) {
	d := written(stored())
	got, err := retain(started(t, d), finished("completed", second))
	if err != nil || got.State != "unavailable" || d.saves != 0 {
		t.Error(got, err, d.saves)
	}
}
