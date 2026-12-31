package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Guide presents the settings as the folder guide reads them.
type Guide struct{ owner *Capability }

func NewGuide(owner *Capability) Guide { return Guide{owner} }

var _ capability.GuideSettings = Guide{}

func (g Guide) GuideDocument(ctx context.Context) *document.Object {
	return presented(ctx, g.owner)
}
