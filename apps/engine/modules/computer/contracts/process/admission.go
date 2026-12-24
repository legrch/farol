package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	execution "github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// issuer admits the one execution. The other interfaces are the process
// service's own ports, which Admit hands to it unchanged.
type issuer interface {
	Admit(context.Context, execution.AdmitQuery) (*execution.AdmitResult, error)
}
type (
	preparer interface{ processsvc.InvocationPreparer }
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
		// The nil issuer refuses a cancelled request before anything else.
		issuer = (*execution.Service)(nil)
	}
	admitted, err := issuer.Admit(ctx, execution.AdmitQuery{Kind: authority.Shell})
	if err != nil {
		return nil, failure(err)
	}
	lease := admitted.Lease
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
