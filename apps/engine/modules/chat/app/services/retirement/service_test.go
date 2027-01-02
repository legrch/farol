package retirement

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestRetirementPreparesOnceAndKeepsItsPublication(t *testing.T) {
	m := &recordingPublisher{}
	cells := &retirementCells{}
	r := cells.retirement(t, m)
	out, err := r.PrepareRetirement(context.Background(), PrepareRetirementCommand{HandoffID: "handoff-1"})
	if err != nil || out.Publication.HandoffID != "handoff-1" || out.Publication.Binding != binding() || r.publication == nil || *r.publication != out.Publication {
		t.Fatal("prepare", out, err)
	}
	if out, err = r.PrepareRetirement(context.Background(), PrepareRetirementCommand{HandoffID: "handoff-2"}); out != nil || err != domain.ErrHandoffRefused {
		t.Fatal("second prepare", out, err)
	}
	if cells.freezes != 1 || m.calls != 1 || cells.gate.inside {
		t.Fatal("prepare repeated or kept the gate", cells.freezes, m.calls)
	}
}
