package boot

import (
	"context"
	"sync"

	computerport "github.com/legrch/farol/modules/computer/app/port"
	execution "github.com/legrch/farol/modules/computer/app/services/execution"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
	"github.com/legrch/farol/modules/computer/domain/authority"
	delegation "github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/modules/task/domain/task"
	claude "github.com/legrch/farol/modules/task/infra/clients/claude"
	processpeer "github.com/legrch/farol/modules/task/infra/peer/process"
)

// ClaudeProcessInputs belongs to trusted Root composition. Issuer captures the
// SAME Task admission facade and Computer ceiling; none of these values is a
// request or a positive native grant. Production must supply qualified native
// preparation/reservation and a fresh route-specific Host Recheck separately.
type ClaudeProcessInputs struct {
	Issuer   *execution.Service
	Preparer processsvc.InvocationPreparer
	// Nil selects the original Task route's durable reservation in Root.
	// Explicit ports belong to trusted composition, never request data.
	Reservations processsvc.Reservation
	Clock        computerport.Clock
	Recheck      func(context.Context, claude.Selection) (task.Capabilities, error)
	Output       func(context.Context, task.Reference, string) error
}

// newTaskClaudeProvider supplies Task's deferred Claude provider with the one
// construction Computer's published contract cannot express: the shell lease and
// the process owner over that same execution. NewTaskRuntime selects Process.
func newTaskClaudeProvider(in *ClaudeTaskInputs) (*claude.Provider, error) {
	process, operation := *in.Process, in.OperationID
	if err := delegation.CheckHost(process.Issuer, process.Preparer, process.Reservations, process.Clock, process.Recheck); err != nil {
		return nil, err
	}
	provider, err := claude.NewProvider(claude.ProviderOptions{Selection: in.Selection, OperationID: operation, Recheck: process.Recheck, Output: process.Output, Clock: process.Clock.Now,
		Admit: func(ctx context.Context) (processpeer.Lease, error) {
			lease, err := process.Issuer.Admit(ctx, authority.Shell)
			if err != nil {
				return processpeer.Lease{}, err
			}
			b := lease.Binding()
			return processpeer.Lease{AuthorityID: lease.Participant().Grant.AuthorityID,
				Scope: task.AdmissionBinding{OwnerID: b.Identity.OwnerID, SessionID: b.Identity.SessionID, TaskID: b.Identity.TaskID, TaskEpoch: b.Identity.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID},
				Open: func() (*processct.Contract, error) {
					service, err := processsvc.NewForInvocation(operation, lease, process.Preparer, process.Reservations, &sync.Mutex{}, process.Clock)
					if err != nil {
						return nil, err
					}
					return processct.New(service)
				}}, nil
		}})
	if err != nil {
		return nil, taskRuntimeError(err)
	}
	return provider, nil
}
