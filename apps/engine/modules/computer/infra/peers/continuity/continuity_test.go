package continuity

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/continuity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// concluded is a labelled double of Chat's contract.
type concluded struct {
	answer continuity.ConclusionResponse
	err    error
}

func (c concluded) Conclusion(context.Context, continuity.ConclusionRequest) (*continuity.ConclusionResponse, error) {
	return &c.answer, c.err
}

func TestTheFenceIsWhatChatConcluded(t *testing.T) {
	kept := continuity.ConclusionResponse{Concluded: true, Status: "kept", Code: "EXECUTION_FENCE_UNRECONCILED", Held: true}
	want := connector.FenceRecovery{Status: "kept", Code: "EXECUTION_FENCE_UNRECONCILED", Held: true}
	if got := (&Client{chat: concluded{answer: kept}}).Fence(); got == nil || *got != want {
		t.Fatal(got)
	}
	for name, outcome := range map[string]concluded{"nothing concluded": {}, "no answer": {answer: kept, err: errors.New("gone")}} {
		if got := (&Client{chat: outcome}).Fence(); got != nil {
			t.Fatal(name, got)
		}
	}
}
