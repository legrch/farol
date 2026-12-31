package folder

import (
	"testing"
)

func TestOnlyTheFirstFollowUpOfAnAdditionIsNewlyAdded(t *testing.T) {
	_, s := opened(t, "ready")
	s.addedID, s.addedGeneration = folderA, 7
	if s.NewlyAdded("", 7) || s.NewlyAdded(folderB, 7) || s.NewlyAdded(folderA, 8) || !s.NewlyAdded(folderA, 7) || s.NewlyAdded(folderA, 7) {
		t.Fatal("not the first follow-up alone")
	}
}
