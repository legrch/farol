// Package handoff lets the participant of a granted connector see the owner's
// coding tasks that no Chat turn started, start one, steer it, follow it up and
// stop it. The rules of who may see and do what are here and in the capabilities
// it asks; how a task is written stays with the Task service.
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
	// Access says what a party may be told and change now.
	Access capability.HandoffAccess
	// Observation looks at a stored task.
	Observation capability.HandoffObservation
	// Effects admits, stores and sends a change.
	Effects   capability.HandoffEffects
	Revisions clientport.Revisions
	Clock     clock.Clock
}

type Service struct {
	d Dependencies
	// rights are those of the run: they say what a status may offer and whether
	// a read may start a server.
	rights Rights
	// within is the run's WithDeadline, under which a read looks.
	within func(context.Context, time.Time) (context.Context, context.CancelFunc)
}

func New(d Dependencies) (*Service, error) {
	if d.Origin == (codexdomain.ProfileOrigin{}) || d.Journal == nil || d.Lifetime == nil || d.Grants == nil || d.Access == nil || d.Observation == nil || d.Effects == nil || d.Revisions == nil || d.Clock == nil {
		return nil, task.ErrUnavailable
	}
	return &Service{d: d}, nil
}

// Row is a task as the journal has it. DispatchID is empty until its first turn
// is known; Pending is the action whose outcome is not known.
type Row struct {
	TaskID, DispatchID string
	Lifecycle          task.Lifecycle
	Pending            task.Action
	CancelRequested    bool
	Revision           uint64
}

func row(found repo.ProfileTask) Row {
	t := found.Snapshot.Task
	return Row{TaskID: t.ID, DispatchID: t.DispatchID, Lifecycle: t.Lifecycle, Pending: found.Pending, CancelRequested: t.CancelRequested, Revision: found.Snapshot.Revision}
}
