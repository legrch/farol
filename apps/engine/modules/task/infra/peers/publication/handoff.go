package publication

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
)

// Handoff reads grants for this host and retains the exact read needed to stop.
// Only launch rights enable observation and control.
func (p Publication) Handoff(read tasklaunch.Read, scratch func(context.Context) (store.Scratch, error), verifier func() codexclient.SelectionVerifier, now func() time.Time) Grants {
	return Grants{Publication: p, HostID: read.HostID, Scratch: scratch, Verifier: verifier, Now: now, See: read.Handoff.See, Create: read.Handoff.Create, Control: read.Handoff.Control, Retained: new(Retained)}
}

// Owners joins the current grants to the latest measured stop authority.
func (g Grants) Owners(measured func() *sourcect.Controls) Owners {
	return Owners{Grants: g, Measured: Measured(measured)}
}
