package folder

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestOnlyTheFirstFollowUpOfAnAdditionIsNewlyAdded(t *testing.T) {
	_, s := opened(t, "ready")
	s.addedID, s.addedGeneration = folderA, 7
	if s.NewlyAdded(capabilityport.NewlyAddedParams{
		WorkspaceID: "",
		Generation:  7,
	}) || s.NewlyAdded(capabilityport.NewlyAddedParams{
		WorkspaceID: folderB,
		Generation:  7,
	}) || s.NewlyAdded(capabilityport.NewlyAddedParams{
		WorkspaceID: folderA,
		Generation:  8,
	}) || !s.NewlyAdded(capabilityport.NewlyAddedParams{
		WorkspaceID: folderA,
		Generation:  7,
	}) || s.NewlyAdded(capabilityport.NewlyAddedParams{
		WorkspaceID: folderA,
		Generation:  7,
	}) {
		t.Fatal("not the first follow-up alone")
	}
}
