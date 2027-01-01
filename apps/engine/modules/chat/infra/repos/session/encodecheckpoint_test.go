//go:build darwin || linux

package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestCheckpointChecksTheContentBudgetInBothDirections(t *testing.T) {
	e := loose(t, binding, "checkpoint", 123)
	raw := must(EncodeCheckpoint(e, contentBudget))(t)
	value := parsed(t, string(raw))
	if got, err := DecodeCheckpoint(value, binding, contentBudget); err != nil || got.Identity() != e.Identity() {
		t.Fatal(got, err)
	}
	if _, err := DecodeCheckpoint(value, otherBinding("other"), contentBudget); err != checkpointMismatch {
		t.Fatal(err)
	}
	if data, err := EncodeCheckpoint(e, 1); err != domain.ErrCheckpointContentOversized || data != nil {
		t.Fatal(data, err)
	}
	if _, err := DecodeCheckpoint(value, binding, 1); err != domain.ErrCheckpointContentOversized {
		t.Fatal(err)
	}
}
