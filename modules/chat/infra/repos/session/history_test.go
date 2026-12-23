//go:build darwin || linux

package session

import (
	"testing"

	"github.com/legrch/farol/modules/chat/domain/session"
)

func attemptAt(operation string, phase Progress) Attempt {
	return Attempt{
		OperationID: operation, Binding: binding, Source: session.RetainedAgent,
		SourceBoundary: "boundary-1", Phase: phase,
	}
}

func TestASummarySendOnlyMovesForwardAndKeepsItsMessages(t *testing.T) {
	s := opened(t, root(t))
	text := func(v string) *string { return &v }
	attempt := attemptAt("operation-1", Prepared)
	check(t, s.PutAttempt(ctx, attempt))
	check(t, s.PutAttempt(ctx, attempt))
	attempt.Phase, attempt.ConversationURL, attempt.TurnUserID = PossibleSend, text("url"), text("user")
	check(t, s.PutAttempt(ctx, attempt))
	for _, change := range []func(*Attempt){
		func(a *Attempt) { a.Phase = Prepared }, func(a *Attempt) { a.ConversationURL = nil },
		func(a *Attempt) { a.TurnUserID = text("x") }, func(a *Attempt) { a.Source = session.CanonicalHistory },
		func(a *Attempt) { a.SourceBoundary = "x" },
	} {
		next := attempt
		change(&next)
		refusal(t, s.PutAttempt(ctx, next), "CONTEXT_SUMMARY_ATTEMPT_CONFLICT")
	}
	attempt.Phase, attempt.TurnAssistantID = Unresolved, text("reply")
	check(t, s.PutAttempt(ctx, attempt))
	got, found, err := s.Attempt(ctx, binding, "operation-1")
	check(t, err)
	if !found || got.Phase != Unresolved || *got.TurnAssistantID != "reply" {
		t.Errorf("%v %+v", found, got)
	}
	attempt.TurnUserID = nil
	refusal(t, s.PutAttempt(ctx, attempt), "CONTEXT_SUMMARY_ATTEMPT_INVALID")
}

func TestListsEveryAttemptAndRefusesPastAnUnreadableOne(t *testing.T) {
	s := opened(t, root(t))
	if got, err := s.Attempts(ctx, binding); len(got) != 0 || err != nil {
		t.Fatal(got, err)
	}
	for _, operation := range []string{"operation-1", "operation-2"} {
		check(t, s.PutAttempt(ctx, attemptAt(operation, Prepared)))
	}
	if got, err := s.Attempts(ctx, binding); len(got) != 2 || err != nil {
		t.Fatal(got, err)
	}
	check(t, s.DeleteAttempt(ctx, binding, "operation-1"))
	if got, err := s.Attempts(ctx, binding); len(got) != 1 || err != nil {
		t.Fatal(got, err)
	}
	put(t, Keyed(s.layout.Attempts(binding), "operation-3"), "{", 0o600)
	_, err := s.Attempts(ctx, binding)
	refusal(t, err, "CONTEXT_SUMMARY_ATTEMPT_CORRUPT")
	_, _, err = s.Attempt(ctx, binding, "")
	refusal(t, err, "CONTEXT_SUMMARY_ATTEMPT_ID_INVALID")
	refusal(t, s.DeleteAttempt(ctx, binding, ""), "CONTEXT_SUMMARY_ATTEMPT_ID_INVALID")
}

func TestARetirementOnlyMovesToALaterEpoch(t *testing.T) {
	s := opened(t, root(t))
	first := Retirement{"operation-1", binding, 2, "cursor-1"}
	check(t, s.PutRetirement(ctx, first))
	check(t, s.PutRetirement(ctx, first))
	for _, epoch := range []int64{1, 2} {
		refusal(t, s.PutRetirement(ctx, Retirement{"operation-2", binding, epoch, "cursor-2"}), "CONTEXT_RETIREMENT_CONFLICT")
	}
	later := Retirement{"operation-2", binding, 3, "cursor-2"}
	check(t, s.PutRetirement(ctx, later))
	got, found, err := s.Retirement(ctx, binding)
	check(t, err)
	if !found || got != later {
		t.Errorf("%v %+v", found, got)
	}
	refusal(t, s.PutRetirement(ctx, Retirement{}), "CONTEXT_RETIREMENT_INVALID")
}
