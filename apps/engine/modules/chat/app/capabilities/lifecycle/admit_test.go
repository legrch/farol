package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestActualAdmissionMintsFixedHandleOnlyAfterKnownCommit(t *testing.T) {
	s, j, _, _ := holder(t)
	h := admit(t, s, "1")
	expectCurrent(t, h, true)
	if j.count() != 1 || s.revision != 1 {
		t.Fatal("admission not persisted")
	}
	if replay, err := admitOn(s, context.Background(), route("1"), intentDigest); err != nil || replay != h || j.count() != 1 {
		t.Fatal("replay minted another owner", err)
	}
	changed := route("1")
	changed.TaskEpoch++
	if _, err := admitOn(s, context.Background(), changed, intentDigest); !errors.Is(err, domain.ErrTurnConflict) {
		t.Fatal("body epoch rebound admitted", err)
	}
	changed = route("1")
	changed.ParticipantID = "other"
	if _, err := admitOn(s, context.Background(), changed, intentDigest); !errors.Is(err, domain.ErrTurnConflict) {
		t.Fatal("participant rebound", err)
	}
	changed = route("2")
	changed.BackendGeneration = "other"
	if _, err := admitOn(s, context.Background(), changed, intentDigest); !errors.Is(err, domain.ErrLifecycleMismatch) {
		t.Fatal("wrong incarnation", err)
	}
	if _, err := admitOn(s, context.Background(), route("2"), "private body"); !errors.Is(err, domain.ErrTurnInvalid) {
		t.Fatal("invalid digest", err)
	}
	if j.count() != 1 {
		t.Fatal("invalid admission wrote journal")
	}
	if err := h.WithCurrent(context.Background(), func(c *capabilityport.CurrentTurn) error {
		c.Binding.TaskID = "mutated"
		c.Turn.Phase = turn.Delivered
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	expectCurrent(t, h, true)
	other, _, _, _ := holder(t)
	if _, err := other.stage(context.Background(), h, false, nil); !errors.Is(err, domain.ErrLifecycleInvalid) {
		t.Fatal("foreign handle accepted", err)
	}
	forged := *h
	if err := forged.WithCurrent(context.Background(), func(*capabilityport.CurrentTurn) error { t.Fatal("copied handle became authority"); return nil }); !errors.Is(err, domain.ErrLifecycleMismatch) {
		t.Fatal(err)
	}
}

func TestJournalPublicationBeforeLostReplyNeverMintsAdmission(t *testing.T) {
	for _, fault := range []string{"error", "nil", "revision", "scope", "entry"} {
		t.Run(fault, func(t *testing.T) {
			s, j, b, _ := holder(t)
			j.fault = fault
			h, err := admitOn(s, context.Background(), route("1"), intentDigest)
			if h != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) || j.count() != 1 {
				t.Fatal("unknown admission", h, err)
			}
			if _, err := admitOn(s, context.Background(), route("1"), intentDigest); !errors.Is(err, domain.ErrLifecycleUnsettled) || j.count() != 1 {
				t.Fatal("journal retried", err)
			}
			if _, err := prepareOn(s, context.Background(), 1000); !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatal(err)
			}
			if prepares, sends := b.counts(); prepares != 0 || sends != 0 {
				t.Fatal("effect after uncertain journal")
			}
		})
	}
}

func admitOn(s *Capability, ctx context.Context, b turn.TurnBinding, digest string) (*handle, error) {
	return s.admit(ctx, b, digest, nil)
}
