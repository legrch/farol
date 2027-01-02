//go:build !darwin && !linux

package probe

import (
	"context"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestNothingRunsHere(t *testing.T) {
	if _, err := New("").Pick(context.Background(), clientport.PickParams{
		Name:     "/codex",
		Expected: nil,
	}); code(err) != codex.ProbeFailed {
		t.Fatal(err)
	}
}
