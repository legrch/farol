package publication

import (
	"context"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// Handoff reads grants for this host and retains the exact read needed to stop.
// Only launch rights enable observation and control.
func (p Client) Handoff(hostID string, rights task.HandoffRights, scratch func(context.Context) (repoport.Scratch, error), verifier func() selectionclient.SelectionVerifier, now func() time.Time) Grants {
	return Grants{
		Publication: p,
		HostID:      hostID,
		Scratch:     scratch,
		Verifier:    verifier,
		Now:         now,
		See:         rights.See,
		Create:      rights.Create,
		Control:     rights.Control,
		Retained:    new(Retained),
	}
}
