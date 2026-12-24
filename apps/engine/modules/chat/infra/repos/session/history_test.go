//go:build darwin || linux

package session

import (
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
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
	first := Retirement{OperationID: "operation-1", Binding: binding, Epoch: 2, SourceCursor: "cursor-1"}
	check(t, s.PutRetirement(ctx, first))
	check(t, s.PutRetirement(ctx, first))
	for _, epoch := range []int64{1, 2} {
		refusal(t, s.PutRetirement(ctx, Retirement{OperationID: "operation-2", Binding: binding, Epoch: epoch, SourceCursor: "cursor-2"}), "CONTEXT_RETIREMENT_CONFLICT")
	}
	later := Retirement{OperationID: "operation-2", Binding: binding, Epoch: 3, SourceCursor: "cursor-2"}
	check(t, s.PutRetirement(ctx, later))
	got, found, err := s.Retirement(ctx, binding)
	check(t, err)
	if !found || got != later {
		t.Errorf("%v %+v", found, got)
	}
	refusal(t, s.PutRetirement(ctx, Retirement{}), "CONTEXT_RETIREMENT_INVALID")
}

// raced runs second while first stands between what it read and what it is
// about to publish, and returns both answers.
func raced(t *testing.T, dir string, first, second func(*Store) error) (error, error) {
	t.Helper()
	a, b := opened(t, dir), opened(t, dir)
	paused, resume, waiting := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once, told sync.Once
	a.disk.around = func(step string, do func() error) error {
		if step == "create" {
			once.Do(func() { close(paused); <-resume })
		}
		return do()
	}
	b.contended = func() { told.Do(func() { close(waiting) }) }
	one, two := make(chan error, 1), make(chan error, 1)
	go func() { one <- first(a) }()
	<-paused
	go func() { two <- second(b) }()
	// Either second waits for first, or it has run beside it.
	select {
	case <-waiting:
	case err := <-two:
		two <- err
	}
	close(resume)
	return <-one, <-two
}

// Two writers of one context never leave less evidence than the further one
// recorded.
func TestASecondWriterCannotRollEvidenceBack(t *testing.T) {
	text := func(v string) *string { return &v }
	prepared := attemptAt("operation-1", Prepared)
	sent := prepared
	sent.Phase, sent.ConversationURL = PossibleSend, text("url")
	unresolved := sent
	unresolved.Phase, unresolved.TurnUserID = Unresolved, text("user")
	summary := Summary{OperationID: "operation-1", Binding: binding, ProviderOperationID: "provider-1", SourceCursor: "cursor-1", Content: content("goal")}
	other := summary
	other.SourceCursor = "cursor-2"
	put := func(a Attempt) func(*Store) error { return func(s *Store) error { return s.PutAttempt(ctx, a) } }
	stored := func(t *testing.T, s *Store) (Attempt, bool) {
		t.Helper()
		got, found, err := s.Attempt(ctx, binding, "operation-1")
		check(t, err)
		return got, found
	}

	t.Run("summary attempt", func(t *testing.T) {
		dir := root(t)
		check(t, put(prepared)(opened(t, dir)))
		one, two := raced(t, dir, put(sent), put(unresolved))
		check(t, one)
		check(t, two)
		if got, _ := stored(t, opened(t, dir)); got.Phase != Unresolved || got.TurnUserID == nil {
			t.Errorf("%+v", got)
		}
	})
	t.Run("retirement", func(t *testing.T) {
		dir := root(t)
		retire := func(epoch int64) func(*Store) error {
			return func(s *Store) error {
				return s.PutRetirement(ctx, Retirement{OperationID: "operation-1", Binding: binding, Epoch: epoch, SourceCursor: "cursor-1"})
			}
		}
		one, two := raced(t, dir, retire(2), retire(3))
		check(t, one)
		check(t, two)
		got, _, err := opened(t, dir).Retirement(ctx, binding)
		check(t, err)
		if got.Epoch != 3 {
			t.Errorf("%+v", got)
		}
	})
	t.Run("received summary", func(t *testing.T) {
		dir := root(t)
		keep := func(v Summary) func(*Store) error { return func(s *Store) error { return s.PutSummary(ctx, v) } }
		one, two := raced(t, dir, keep(summary), keep(other))
		check(t, one)
		refusal(t, two, "CONTEXT_SUMMARY_ID_CONFLICT")
		got, _, err := opened(t, dir).Summary(ctx, binding, "operation-1")
		check(t, err)
		if got.SourceCursor != "cursor-1" {
			t.Errorf("%+v", got)
		}
	})
	t.Run("deleted attempt", func(t *testing.T) {
		dir := root(t)
		check(t, put(prepared)(opened(t, dir)))
		one, two := raced(t, dir, put(sent), func(s *Store) error { return s.DeleteAttempt(ctx, binding, "operation-1") })
		check(t, one)
		check(t, two)
		if got, found := stored(t, opened(t, dir)); found {
			t.Errorf("came back: %+v", got)
		}
	})
	t.Run("deleted summary", func(t *testing.T) {
		dir := root(t)
		one, two := raced(t, dir, func(s *Store) error { return s.PutSummary(ctx, summary) },
			func(s *Store) error { return s.DeleteSummary(ctx, binding, "operation-1") })
		check(t, one)
		check(t, two)
		if _, found, err := opened(t, dir).Summary(ctx, binding, "operation-1"); found || err != nil {
			t.Error("came back", err)
		}
	})
	t.Run("deleted task", func(t *testing.T) {
		dir := root(t)
		var admitted session.Admitted
		one, two := raced(t, dir, func(s *Store) (err error) {
			admitted, err = s.Admit(ctx, binding, 1, asked)
			return err
		}, func(s *Store) error { return s.DeleteTask(ctx, binding) })
		check(t, one)
		if admitted.Grant == nil {
			t.Errorf("%+v", admitted)
		}
		refusal(t, two, "CONTEXT_PUBLICATION_TASK_RETAINED")
	})
}
