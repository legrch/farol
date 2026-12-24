package relay

import (
	"context"
	"encoding/json"
	"slices"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
)

// Mutation is one requested mutation over the published contract. It keeps its
// own copy of the input, so a caller cannot change what was checked.
type Mutation struct{ input mutationct.Operation }

var _ capability.RelayMutation = (*Mutation)(nil)

// NewMutation copies input; an unknown kind becomes none, which Check refuses.
func NewMutation(input mutationct.Operation) *Mutation { return &Mutation{input: clone(input)} }

func (m *Mutation) request(r capability.RelayInvocation) mutationct.ExecuteRequest {
	b := r.Binding
	return mutationct.ExecuteRequest{OperationID: r.OperationID, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: b.TurnGeneration, CallID: r.CallID, WorkspaceID: r.WorkspaceID, Operation: clone(m.input)}
}

// Check validates the whole request before any durable intent.
func (m *Mutation) Check(ctx context.Context, r capability.RelayInvocation) error {
	request := m.request(r)
	if _, err := mutationct.New(mutationsvc.New()).Check(ctx, mutationct.CheckRequest(request)); err != nil {
		return err
	}
	// Reserve room for the framing envelope and relay correlation. Large native
	// payload support does not authorize chunking/retrying a framed mutation.
	raw, err := json.Marshal(request)
	if err != nil || len(raw) > 512*1024 {
		return invalid()
	}
	return nil
}

func clone(input mutationct.Operation) mutationct.Operation {
	switch value := input.(type) {
	case mutationct.Write:
		if value.ExpectedSHA256 != nil {
			hash := *value.ExpectedSHA256
			value.ExpectedSHA256 = &hash
		}
		return value
	case mutationct.Edit:
		value.Edits = slices.Clone(value.Edits)
		return value
	case mutationct.Remove:
		return value
	default:
		return nil
	}
}

func invalid() error {
	return &mutationct.Failure{Code: "COMPUTER_INVALID_REQUEST", Source: "contract", Retry: "never"}
}

// Operation retains its original lease, copied request and service. Observing a
// pending or memory-only result never constructs a replacement execution lease.
type Operation struct {
	mu        sync.Mutex
	attempted bool
	contract  *mutationct.Contract
	request   mutationct.ExecuteRequest
}

var _ capability.RelayOperation = (*Operation)(nil)

// Execute runs the attempt once.
func (o *Operation) Execute(ctx context.Context) (capability.RelayOutcome, error) {
	if o == nil || o.contract == nil || ctx == nil || ctx.Err() != nil {
		return nil, invalid()
	}
	o.mu.Lock()
	if o.attempted {
		o.mu.Unlock()
		return nil, &mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}
	}
	o.attempted = true
	o.mu.Unlock()
	return outcome(o.contract.Execute(ctx, o.request))
}

// Read observes the same attempt and dispatches nothing.
func (o *Operation) Read(ctx context.Context) (capability.RelayOutcome, error) {
	if o == nil || o.contract == nil || ctx == nil || ctx.Err() != nil {
		return nil, invalid()
	}
	response, err := o.contract.Read(ctx, mutationct.ReadRequest(o.request))
	return outcome((*mutationct.ExecuteResponse)(response), err)
}

func outcome(response *mutationct.ExecuteResponse, err error) (capability.RelayOutcome, error) {
	if err != nil {
		return nil, err
	}
	return Outcome{Response: response}, nil
}

// Outcome is the contract response of one attempt.
type Outcome struct{ Response *mutationct.ExecuteResponse }

var _ capability.RelayOutcome = Outcome{}

// Published reports the phase of the attempt and how far it was published.
func (o Outcome) Published() (string, string) {
	if o.Response == nil {
		return "", ""
	}
	return o.Response.Phase, o.Response.Publication
}

// Qualified refuses write owners that lack one of the three ports. A relay
// without write owners is composed with none at all, not with some of them.
func Qualified(owners capability.RelayMutations) error {
	if owners.Repository == nil || owners.Native == nil || owners.Digester == nil {
		return workspacect.StoreUnavailable()
	}
	return nil
}

// Invalid is the refusal of a mutation request outside the contract.
func Invalid() error {
	return &mutationct.Failure{Code: "COMPUTER_INVALID_REQUEST", Source: "contract", Retry: "never"}
}
