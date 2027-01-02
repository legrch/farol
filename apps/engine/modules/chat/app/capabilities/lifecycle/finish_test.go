package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestCompletionDuringPendingWriteFencesWithoutRetentionOrRetry(t *testing.T) {
	s, j, _, results := holder(t)
	h := admit(t, s, "1")
	b := running(t, s, h)
	entered, release := make(chan struct{}), make(chan struct{})
	j.hook = func(w repoport.JournalWrite) {
		if w.Entry.Kind == "delta" {
			close(entered)
			<-release
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := applyOn(s, context.Background(), h, delta(b, 2))
		done <- err
	}()
	<-entered
	if _, err := finishOn(s, context.Background(), h, b, turn.Result{
		ID:      "result",
		Outcome: turn.Completed,
		Code:    "COMPLETED",
	}, []byte("private answer")); !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal(err)
	}
	if results.calls != 0 {
		t.Fatal("parallel result effect")
	}
	close(release)
	if err := <-done; !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("late delta resurrected completion", err)
	}
	expectUnavailable(t, h)
}

func TestFinishRetainsBeforePublicationAndMetadataNeverContainsText(t *testing.T) {
	s, j, _, r := holder(t)
	h := admit(t, s, "1")
	binding := running(t, s, h)
	result := turn.Result{
		ID:      "result",
		Outcome: turn.Completed,
		Code:    "COMPLETED",
	}
	answer := []byte("private answer bytes")
	r.hook = func(request repoport.RetainResultParams) {
		expectUnavailable(t, h)
		if request.Binding != h.fixed || request.Result != result || string(request.Payload) != string(answer) {
			t.Fatal("wrong retention scope")
		}
		request.Payload[0] = 'X' // port input cannot mutate caller bytes
	}
	view, err := finishOn(s, context.Background(), h, binding, result, answer)
	if err != nil || view.Phase != turn.ResultReady || string(answer) != "private answer bytes" || string(r.payload) != "private answer bytes" {
		t.Fatal(view, err)
	}
	expectCurrent(t, h, false)
	writes := j.count()
	if _, err := finishOn(s, context.Background(), h, binding, result, answer); !errors.Is(err, domain.ErrTurnTransition) || r.calls != 1 || j.count() != writes {
		t.Fatal("retention effect repeated", err)
	}
	data, err := json.Marshal(j.writes)
	if err != nil || strings.Contains(string(data), "fixture private prompt") || strings.Contains(string(data), "private answer bytes") {
		t.Fatal("private content retained in metadata", err)
	}
}

func TestUnknownRetentionCannotPublishTerminalAbsence(t *testing.T) {
	for _, fault := range []string{"error", "nil", "binding", "result", "bytes"} {
		t.Run(fault, func(t *testing.T) {
			s, j, _, r := holder(t)
			h := admit(t, s, "1")
			binding := running(t, s, h)
			r.fault = fault
			writes := j.count()
			if _, err := finishOn(s, context.Background(), h, binding, turn.Result{
				ID:      "result",
				Outcome: turn.Completed,
				Code:    "COMPLETED",
			}, []byte("answer")); !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatal(err)
			}
			if j.count() != writes {
				t.Fatal("published unknown retention")
			}
			expectUnavailable(t, h)
			if _, err := finishOn(s, context.Background(), h, binding, turn.Result{
				ID:      "result",
				Outcome: turn.Completed,
				Code:    "COMPLETED",
			}, []byte("answer")); !errors.Is(err, domain.ErrLifecycleUnsettled) || r.calls != 1 {
				t.Fatal("retention retried", err)
			}
		})
	}
}

func TestRevocationWhileRetainingResultRejectsLateRetentionReply(t *testing.T) {
	s, j, _, r := holder(t)
	h := admit(t, s, "1")
	binding := running(t, s, h)
	entered, release := make(chan struct{}), make(chan struct{})
	r.hook = func(repoport.RetainResultParams) { close(entered); <-release }
	writes := j.count()
	done := make(chan error, 1)
	go func() {
		_, err := finishOn(s, context.Background(), h, binding, turn.Result{
			ID:      "result",
			Outcome: turn.Completed,
			Code:    "COMPLETED",
		}, []byte("answer"))
		done <- err
	}()
	<-entered
	expectUnavailable(t, h)
	if _, err := cancelOn(s, context.Background(), h, "cancel"); !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("late retention reopened route", err)
	}
	expectUnavailable(t, h)
	if j.count() != writes || r.calls != 1 {
		t.Fatal("IO after revoked retention")
	}
}

func finishOn(s *Capability, ctx context.Context, h *handle, binding turn.Binding, result turn.Result, payload []byte) (*turn.Snapshot, error) {
	if h.owner != s {
		return nil, domain.ErrLifecycleInvalid
	}
	return h.finish(ctx, binding, result, payload, nil)
}

func TestNotSentRetentionMetadataMismatchRemainsFenced(t *testing.T) {
	s, b, j, retained := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.sendReplyFault = "not-sent"
	retained.fault = "conversation-missing"
	if err := c.Send(context.Background(), 100); !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("mismatched not-sent metadata accepted", err)
	}
	writes := j.count()
	if _, err := c.Result(context.Background()); !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("uncertain not-sent retention became readable", err)
	}
	if err := c.Send(context.Background(), 100); !errors.Is(err, domain.ErrLifecycleUnsettled) || j.count() != writes || retained.calls != 1 || len(b.sent) != 1 {
		t.Fatal("not-sent uncertainty allowed another effect", err)
	}
}

func TestConversationRetentionPreservesPartialFailureMetadata(t *testing.T) {
	for _, terminal := range []struct {
		kind    browser.ObservationKind
		outcome turn.Outcome
	}{
		{browser.Refused, turn.Refused}, {browser.OutcomeUnknown, turn.UnknownOutcome},
	} {
		t.Run(string(terminal.kind), func(t *testing.T) {
			s, b, _, retained := conversationOwner(t)
			c, _ := createPrepared(t, s)
			b.events = observations("user", "reply", "partial output")
			b.events[2].Kind = terminal.kind
			if err := c.Send(context.Background(), 100); err != nil {
				t.Fatal(err)
			}
			observeOK(t, c)
			observeOK(t, c)
			var captured repoport.RetainResultParams
			retained.hook = func(r repoport.RetainResultParams) { captured = r }
			observeOK(t, c)
			m := captured.Conversation
			if captured.Result.Outcome != terminal.outcome || string(captured.Payload) != "partial output" ||
				m.ProviderConversationID != "fixture-conversation" || m.ProviderUserTurnID != "user" || m.ProviderReplyID != "reply" || m.Complete ||
				m.Requested != selected() || m.Evidence.EvidenceID == "" || !m.Valid(captured.Result, captured.Payload) {
				t.Fatal("partial failure was lost or upgraded to complete")
			}
		})
	}
}

func TestConversationRetentionMetadataMismatchFencesTerminal(t *testing.T) {
	for _, fault := range []string{"conversation", "conversation-missing"} {
		t.Run(fault, func(t *testing.T) {
			s, b, j, retained := conversationOwner(t)
			c, _ := createPrepared(t, s)
			b.events = observations("user", "reply", "answer")
			if err := c.Send(context.Background(), 100); err != nil {
				t.Fatal(err)
			}
			observeOK(t, c)
			observeOK(t, c)
			writes := j.count()
			retained.fault = fault
			if err := c.Observe(context.Background(), 100); !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatalf("mismatched retention became terminal: %v", err)
			}
			if _, err := c.Result(context.Background()); !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatalf("uncertain result became readable: %v", err)
			}
			if err := c.Observe(context.Background(), 100); !errors.Is(err, domain.ErrLifecycleUnsettled) || retained.calls != 1 || j.count() != writes || len(b.sent) != 1 {
				t.Fatal("uncertain retention was retried or journaled")
			}
		})
	}
}

func TestNotSentRetentionKeepsSelectionWithoutInventingProviderTurns(t *testing.T) {
	s, b, _, retained := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.sendReplyFault = "not-sent"
	var captured repoport.RetainResultParams
	retained.hook = func(r repoport.RetainResultParams) { captured = r }
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	result, err := c.Result(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m := captured.Conversation
	if m.Requested != selected() || m.Evidence != result.Evidence || m.Observed != result.Observed ||
		m.ProviderConversationID != "" || m.ProviderUserTurnID != "" || m.ProviderReplyID != "" || m.Complete || len(captured.Payload) != 0 {
		t.Fatal("known not-sent metadata lost or fabricated")
	}
}
