package publication

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

// Handoff reads grants for this host and retains the exact read needed to stop.
// Only launch rights enable observation and control.
func (p Publication) Handoff(hostID string, rights task.HandoffRights, scratch func(context.Context) (store.Scratch, error), verifier func() codexclient.SelectionVerifier, now func() time.Time) Grants {
	return Grants{Publication: p, HostID: hostID, Scratch: scratch, Verifier: verifier, Now: now, See: rights.See, Create: rights.Create, Control: rights.Control, Retained: new(Retained)}
}

// Owners joins the current grants to the latest measured stop authority.
func (g Grants) Owners(measured func() *sourcect.Controls) Owners {
	return Owners{Grants: g, Measured: Measured(measured)}
}
