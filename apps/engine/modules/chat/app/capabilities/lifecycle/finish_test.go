package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestCompletionDuringPendingWriteFencesWithoutRetentionOrRetry(t *testing.T) {
	s, j, _, results := owner(t)
	h := admit(t, s, "1")
	b := running(t, s, h)
	entered, release := make(chan struct{}), make(chan struct{})
	j.hook = func(w repo.JournalWrite) {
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
	if _, err := finishOn(s, context.Background(), h, b, turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}, []byte("private answer")); !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatal(err)
	}
	if results.calls != 0 {
		t.Fatal("parallel result effect")
	}
	close(release)
	if err := <-done; !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatal("late delta resurrected completion", err)
	}
	expectUnavailable(t, h)
}

func TestFinishRetainsBeforePublicationAndMetadataNeverContainsText(t *testing.T) {
	s, j, _, r := owner(t)
	h := admit(t, s, "1")
	binding := running(t, s, h)
	result := turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}
	answer := []byte("private answer bytes")
	r.hook = func(request store.RetainRequest) {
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
	if _, err := finishOn(s, context.Background(), h, binding, result, answer); !errors.Is(err, turn.Transition) || r.calls != 1 || j.count() != writes {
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
			s, j, _, r := owner(t)
			h := admit(t, s, "1")
			binding := running(t, s, h)
			r.fault = fault
			writes := j.count()
			if _, err := finishOn(s, context.Background(), h, binding, turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}, []byte("answer")); !errors.Is(err, domainlifecycle.Unsettled) {
				t.Fatal(err)
			}
			if j.count() != writes {
				t.Fatal("published unknown retention")
			}
			expectUnavailable(t, h)
			if _, err := finishOn(s, context.Background(), h, binding, turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}, []byte("answer")); !errors.Is(err, domainlifecycle.Unsettled) || r.calls != 1 {
				t.Fatal("retention retried", err)
			}
		})
	}
}

func TestRevocationWhileRetainingResultRejectsLateRetentionReply(t *testing.T) {
	s, j, _, r := owner(t)
	h := admit(t, s, "1")
	binding := running(t, s, h)
	entered, release := make(chan struct{}), make(chan struct{})
	r.hook = func(store.RetainRequest) { close(entered); <-release }
	writes := j.count()
	done := make(chan error, 1)
	go func() {
		_, err := finishOn(s, context.Background(), h, binding, turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}, []byte("answer"))
		done <- err
	}()
	<-entered
	expectUnavailable(t, h)
	if _, err := cancelOn(s, context.Background(), h, "cancel"); !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatal("late retention reopened route", err)
	}
	expectUnavailable(t, h)
	if j.count() != writes || r.calls != 1 {
		t.Fatal("IO after revoked retention")
	}
}

func finishOn(s *Capability, ctx context.Context, h *handle, binding turn.Binding, result turn.Result, payload []byte) (*turn.Snapshot, error) {
	if h.owner != s {
		return nil, domainlifecycle.Invalid
	}
	return h.finish(ctx, binding, result, payload, nil)
}
