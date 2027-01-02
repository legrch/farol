package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Origin names the profile, backend and owner of the publication as they are
// now. An absent publication has none.
func (p Client) Origin() codex.ProfileOrigin {
	if p.published == nil {
		return codex.ProfileOrigin{}
	}
	served, ok := p.published.Identity(context.Background())
	if !ok {
		return codex.ProfileOrigin{}
	}
	return codex.ProfileOrigin{
		ProfileID:         served.ProfileID,
		BackendGeneration: served.BackendGeneration,
		OwnerID:           served.OwnerID,
	}
}
