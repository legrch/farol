package process

import (
	"context"

	execution "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
)

// issuer admits one execution from the selected ceiling.
type issuer interface {
	AdmitShell(context.Context) (*execution.Lease, error)
}

type (
	preparer interface{ client.InvocationPreparer }
	reserver interface{ processsvc.Reservation }
	timer    interface{ port.Clock }
	locker   interface{ processsvc.Gate }
)

// Admission admits the one shell execution of a selected operation and opens
// the process contract over that SAME execution. Constructing it admits
// nothing, and none of what it holds is a request value.
type Admission struct {
	operation    string
	issuer       issuer
	preparer     preparer
	reservations reserver
	clock        timer
	gate         locker
}

// NewAdmission holds trusted composition's choice for one operation. gate is
// the lock of that operation's one process.
func NewAdmission(operation string, issuer issuer, preparer preparer, reservations reserver, clock timer, gate locker) *Admission {
	return &Admission{operation: operation, issuer: issuer, preparer: preparer, reservations: reservations, clock: clock, gate: gate}
}

// Lease is the independent correlation of one admitted execution. It grants
// nothing by itself: Open is the only way to the process it admits.
type Lease struct {
	AuthorityID, OwnerID, SessionID, TaskID string
	TaskEpoch                               uint64
	ParticipantID, TurnID                   string
	// Open builds the process contract over the lease this value describes. It
	// never admits or renews.
	Open func() (*Contract, error)
}

// Admit issues one shell lease from the current owners.
func (a *Admission) Admit(ctx context.Context) (*Lease, error) {
	issuer := a.issuer
	if issuer == nil {
		// A cancelled request is refused before consulting the missing owner.
		issuer = (*execution.Capability)(nil)
	}
	lease, err := issuer.AdmitShell(ctx)
	if err != nil {
		return nil, failure(err)
	}
	b := lease.Binding()
	return &Lease{AuthorityID: lease.Participant().Grant.AuthorityID,
		OwnerID: b.Identity.OwnerID, SessionID: b.Identity.SessionID, TaskID: b.Identity.TaskID, TaskEpoch: b.Identity.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID,
		Open: func() (*Contract, error) {
			service, err := processsvc.NewForInvocation(a.operation, lease, a.preparer, a.reservations, a.gate, a.clock)
			if err != nil {
				return nil, failure(err)
			}
			return New(service)
		}}, nil
}
