package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

// GuideOutcome is the answer to one attempt. A failed operation recorded
// its negative finding. Only done permits the next step.
type GuideOutcome struct {
	Status, Code string
	StopNumber   uint64
	Binding      *folder.Binding
}

type GuideAuthority interface {
	ApplyGuide(context.Context, access.Step) GuideOutcome
}

type GuideFolder interface {
	NewlyAdded(workspaceID string, generation uint64) bool
	Check(context.Context, FolderCheckCommand) (*FolderCheckResult, error)
}

type GuideConnection interface {
	// OwnerStops includes an unconfirmed Disconnect. ConfirmedStops counts
	// through the last Disconnect that received a complete answer of success.
	OwnerStops() uint64
	ConfirmedStops() uint64
	StopGuide(context.Context) GuideOutcome
	StartGuide(ctx context.Context, ownerStops uint64) GuideOutcome
}

type GuideResume interface {
	// OwesGuide observes the permission that GivesBack alone can consume.
	OwesGuide() bool
}

type GuideSettings interface {
	GuideDocument(context.Context) *document.Object
}
