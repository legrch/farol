package probe

import (
	"context"
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestOffRunsNothingAndFailsTheProbe(t *testing.T) {
	probed, err := Off().Pick(context.Background(), clientport.PickParams{Name: "/codex"})
	var failed *domain.CodexFailure
	if probed != (codex.Probed{}) || !errors.As(err, &failed) || failed.Code != codex.ProbeFailed {
		t.Fatal("a probe that runs nothing answered", probed, err)
	}
}
