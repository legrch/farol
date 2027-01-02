//go:build !darwin && !linux

package probe

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestNothingRunsHere(t *testing.T) {
	if _, err := New("").Pick(context.Background(), "/codex", nil); code(err) != codex.ProbeFailed {
		t.Fatal(err)
	}
}
