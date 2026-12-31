// Package handoff lets the participant of a granted connector see the owner's
// coding tasks that no Chat turn started, start one, steer it, follow it up and
// stop it. The rules of who may see and do what are here; how a task is written
// stays with the Task service.
//
// "Accepted" says that the journal has the intent. "Started" is another fact: a
// known receipt that names a Codex turn.
package handoff

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/port/clock"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Dependencies are the ports of one profile lifetime. Origin is that lifetime's.
type Dependencies struct {
	Origin   codexdomain.ProfileOrigin
	Journal  repo.ProfileJournal
	Lifetime capability.HandoffLifetime
	Grants   capability.HandoffGrants
	// Work and Agents give the grant of a stored task by its own journal row.
	Work      capability.AgentWork
	Agents    capability.AgentGrants
	Revisions clientport.Revisions
	IDs       clientport.IDs
	Clock     clock.Clock
}

type Service struct {
	d       Dependencies
	project capability.ProjectAccess
	watch   func()
	// rights are those of the run: they say what a status may offer and whether
	// a read may start a server.
	rights Rights
	// within is the run's WithDeadline, under which a read looks.
	within func(context.Context, time.Time) (context.Context, context.CancelFunc)
}

func New(d Dependencies) (*Service, error) {
	if d.Origin == (codexdomain.ProfileOrigin{}) || d.Journal == nil || d.Lifetime == nil || d.Grants == nil || d.Work == nil || d.Agents == nil || d.Revisions == nil || d.IDs == nil || d.Clock == nil {
		return nil, task.ErrUnavailable
	}
	return &Service{d: d}, nil
}
