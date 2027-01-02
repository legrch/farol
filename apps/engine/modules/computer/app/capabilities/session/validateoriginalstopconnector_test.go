package session

import (
	"context"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

func TestNoOriginalStopRefusesEveryConnector(t *testing.T) {
	err := (NoOriginalStop{}).ValidateOriginalStopConnector(context.Background(), repoport.ValidateOriginalStopConnectorParams{})
	if !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("an original Stop was validated", err)
	}
}
