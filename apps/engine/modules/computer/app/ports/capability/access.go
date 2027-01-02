package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// GuideResult is the answer to one attempt. A failed operation recorded
// its negative finding. Only done permits the next step.
type GuideResult struct {
	Status     string
	Code       string
	StopNumber uint64
	Binding    *folder.Binding
}

type GuideAuthority interface {
	ApplyGuide(context.Context, access.Step) GuideResult
}

type NewlyAddedParams struct {
	WorkspaceID string
	Generation  uint64
}

type GuideFolder interface {
	NewlyAdded(NewlyAddedParams) bool
	Check(context.Context, FolderCheckParams) (*FolderCheckResult, error)
}

type GuideConnection interface {
	// OwnerStops includes an unconfirmed Disconnect. ConfirmedStops counts
	// through the last Disconnect that received a complete answer of success.
	OwnerStops() uint64
	ConfirmedStops() uint64
	StopGuide(context.Context) GuideResult
	StartGuide(ctx context.Context, ownerStops uint64) GuideResult
}

type GuideResume interface {
	// OwesGuide observes the permission that GivesBack alone can consume.
	OwesGuide() bool
}
