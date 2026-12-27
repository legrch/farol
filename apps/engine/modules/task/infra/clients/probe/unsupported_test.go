//go:build !darwin && !linux

package probe

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestNothingRunsHere(t *testing.T) {
	if _, err := New("").Probe(context.Background(), codex.Selected{Path: "/codex"}); code(err) != codex.ProbeFailed {
		t.Fatal(err)
	}
}
