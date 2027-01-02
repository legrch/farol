package operations

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestALabelAnswersTheIndexAndWhetherItWasSaved(t *testing.T) {
	_, store, now := composed(t)
	l, _ := lasting(logged(indexing{store}, now))
	told := []audit.Label{{WorkspaceID: "ws", Label: "Docs"}}
	current, saved, err := l.Label(t.Context(), true, told)
	if err != nil || !saved || !slices.Equal(current, told) {
		t.Fatal(current, saved, err)
	}
}

// indexing takes the owner's index.
type indexing struct {
	*memory
}

func (indexing) SaveLabels([]audit.Label) error { return nil }
