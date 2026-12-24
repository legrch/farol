package relay

import (
	"context"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Issuer mints one lease of a route's sealed ceiling.
type Issuer interface {
	Admit(context.Context, execution.AdmitQuery) (*execution.AdmitResult, error)
}

// Route serves the calls of one attachment over the published contracts.
// Composition supplies the route's own contract selection, its issuer and clock,
// and the boundary form of an authority failure.
type Route struct {
	Contract func(context.Context, peer.TaskBinding, authority.Capability) (*workspacect.Contract, error)
	Issuer   Issuer
	Clock    port.Clock
	Failure  func(error) error
}

var _ capability.RelayRoute = Route{}

// Read takes one read lease for this call and reads one whole file.
func (r Route) Read(ctx context.Context, request capability.RelayInvocation, relativePath string) (*capability.RelayContent, error) {
	b := request.Binding
	contract, err := r.Contract(ctx, taskBinding(b), authority.Read)
	if err != nil {
		return nil, err
	}
	out, err := contract.Read(ctx, workspacect.ReadRequest{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: b.TurnGeneration, CallID: request.CallID, WorkspaceID: request.WorkspaceID, RelativePath: relativePath})
	if err != nil || out == nil {
		return nil, err
	}
	return &capability.RelayContent{OwnerID: out.OwnerID, SessionID: out.SessionID, TaskID: out.TaskID, TaskEpoch: out.TaskEpoch, ParticipantID: out.ParticipantID, TurnID: out.TurnID, Generation: out.Generation, CallID: out.CallID, WorkspaceID: out.WorkspaceID, RelativePath: out.RelativePath, Text: out.Text, Bytes: out.Bytes, SHA256: out.SHA256, Paged: out.Page != nil}, nil
}

// Select binds a Mutation to one write lease and one new mutation service. These
// are existing Computer ports selected by trusted composition: neither a relay
// request nor a Task process reservation can select the journal or adapter.
func (r Route) Select(ctx context.Context, request capability.RelayInvocation, requested capability.RelayMutation, owners capability.RelayMutations) (capability.RelayOperation, error) {
	mutation, ok := requested.(*Mutation)
	if !ok || r.Issuer == nil || ctx == nil || ctx.Err() != nil || owners.Repository == nil || owners.Native == nil || owners.Digester == nil {
		return nil, workspacect.StoreUnavailable()
	}
	input := mutation.request(request)
	if _, err := mutationct.New(mutationsvc.New()).Check(ctx, mutationct.CheckRequest(input)); err != nil {
		return nil, err
	}
	admitted, err := r.Issuer.Admit(ctx, execution.AdmitQuery{Kind: authority.Write})
	if err != nil {
		return nil, r.Failure(err)
	}
	lease := admitted.Lease
	if lease.Binding() != taskBinding(request.Binding) {
		return nil, &mutationct.Failure{Code: "AUTHORITY_TASK_MISMATCH", Source: "task-grant", Retry: "never"}
	}
	service, err := mutationsvc.NewForExecution(input.OperationID, lease, owners.Repository, owners.Native, owners.Digester, &sync.Mutex{}, r.Clock)
	if err != nil {
		return nil, r.Failure(err)
	}
	return &Operation{contract: mutationct.New(service), request: input}, nil
}

// taskBinding is the Computer correlation of one Chat turn.
func taskBinding(b peer.IntentBinding) peer.TaskBinding {
	return peer.TaskBinding{Identity: authority.Identity{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch}, ParticipantID: b.ParticipantID, TurnID: b.TurnID}
}
