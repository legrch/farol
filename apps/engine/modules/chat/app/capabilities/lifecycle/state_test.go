package lifecycle

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func TestInvocationSelectionEvidenceRemainsImmutableWhileQueued(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	ctx := context.Background()
	i := input("1")
	original := i.Selection
	i.Resolution = selection.ModelResolution{
		RequestedAlias:    "configured-cheap",
		RequestedExecutor: "farol",
		RequestedEffort:   "",
		Resolved:          original,
		ConfigSHA256:      strings.Repeat("a", 64),
		TranslationID:     "fixture-default-to-low",
	}
	c, err := createOn(s, ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	check := func(e selection.Evidence) {
		if e.Requested != original || e.Resolution.Resolved != original || e.Resolution.RequestedEffort != "" || e.ResolutionSource != "configured" {
			t.Fatalf("immutable evidence=%+v", e)
		}
	}
	if err := c.WithConversation(ctx, func(state conversation.State) error {
		check(state.Evidence)
		if state.Evidence.AdmissionSource != "unknown" || state.Evidence.ObservationSource != "unknown" || state.Evidence.Observed != (selection.Facts{}).Projection() {
			t.Fatal("ready echoed input as admission/observation")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	i.Selection.ModelID = "edited-model"
	i.Resolution.Resolved = i.Selection
	i.Resolution.ConfigSHA256 = strings.Repeat("b", 64)
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if b.verifies[0].Requested != original {
		t.Fatal("queued selection silently re-resolved")
	}
	if err := c.WithConversation(ctx, func(state conversation.State) error {
		check(state.Evidence)
		if state.Evidence.AdmissionSource != "chat-policy" || state.Evidence.ObservationSource != "field-facts" || state.Evidence.Observed != fixtureFacts(original).Projection() {
			t.Fatal("selection proof strength missing")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := createOn(s, ctx, i); err != domain.ErrTurnConflict {
		t.Fatal("historical selection rewritten")
	}
}
