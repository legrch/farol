package port

import (
	"context"
	"errors"

	wf "github.com/legrch/farol/modules/task/domain/workflow"
)

var (
	ErrWorkflowInvalid     = errors.New("WORKFLOW_INPUT_INVALID")
	ErrWorkflowUnknown     = errors.New("WORKFLOW_OUTCOME_UNKNOWN")
	ErrWorkflowIdentity    = errors.New("WORKFLOW_IDENTITY_MISMATCH")
	ErrWorkflowUnavailable = errors.New("WORKFLOW_UNAVAILABLE")
	ErrWorkflowState       = errors.New("WORKFLOW_STATE_REFUSED")
)

type WorkflowReference struct{ SessionID, ThreadID, TurnID, InvocationID string }
type WorkflowReceiptState string

const (
	WorkflowKnown   WorkflowReceiptState = "known"
	WorkflowUnknown WorkflowReceiptState = "outcome_unknown"
	WorkflowRefused WorkflowReceiptState = "refused"
)

// WorkflowRecord comes from the original Task operation, not a latest-task guess.
// Found=false is allowed only after a known successful missing-operation query.
type WorkflowRecord struct {
	Found                       bool
	TaskID, OperationID, Action string
	State                       WorkflowReceiptState
	Outcome                     wf.State
	Reference                   WorkflowReference
	Output                      string
	CancelRequested             bool
}
type WorkflowSelection struct{ Provider, ProjectID, WorkspaceID, ModelAlias, Effort string }
type WorkflowLaunch struct {
	TaskID, OperationID, Message string
	Selection                    WorkflowSelection
	Parent                       wf.Parent
}

// WorkflowTarget binds controls/delivery to the workflow's original dispatch. The
// adapter must check it atomically inside the existing Task mutation owner;
// a read-then-mutate comparison alone cannot guard a concurrent continuation.
type WorkflowTarget struct {
	TaskID, OperationID, ExpectedDispatchID string
	Reference                               WorkflowReference
}
type WorkflowFollowup struct {
	TaskID, OperationID, ExpectedDispatchID, Message string
	Resume                                           bool
}
type WorkflowResult struct {
	TaskID, DispatchID string
	Reference          WorkflowReference
	Outcome            wf.State
	Output             string
	Retained           bool
}

// WorkflowTasks is consumer-owned. Boot maps the published control DTO facade on
// the SAME selected Task service used by admission, observation and delivery.
// Read never calls a provider. Observe may observe only the exact known running
// operation through Task. Mutations retain Task's intention-before-effect fence.
type WorkflowTasks interface {
	Read(context.Context, string, string) (WorkflowRecord, error)
	Resolve(context.Context, WorkflowSelection) (map[wf.Capability]bool, error)
	Create(context.Context, WorkflowLaunch) (WorkflowRecord, error)
	Observe(context.Context, string) (WorkflowResult, error)
	Cancel(context.Context, WorkflowTarget) (WorkflowRecord, error)
	Deliver(context.Context, WorkflowTarget) (WorkflowRecord, error)
	Followup(context.Context, WorkflowFollowup) (WorkflowRecord, error)
}

type WorkflowMode uint8

const (
	// WorkflowReconnect is observation only. Missing children stay unknown, not eligible.
	WorkflowReconnect WorkflowMode = iota
	// WorkflowAdmitNew requires the caller's immutable plan and explicit runtime admission.
	WorkflowAdmitNew
)

type WorkflowDeliveryState string

const (
	WorkflowDeliveryPending      WorkflowDeliveryState = "pending"
	WorkflowDeliveryAcknowledged WorkflowDeliveryState = "acknowledged"
	WorkflowDeliveryUnknown      WorkflowDeliveryState = "outcome_unknown"
	WorkflowDeliveryRefused      WorkflowDeliveryState = "refused"
)

type WorkflowCancellationState string

const (
	WorkflowCancellationPending      WorkflowCancellationState = "not_requested"
	WorkflowCancellationAcknowledged WorkflowCancellationState = "requested"
	WorkflowCancellationUnknown      WorkflowCancellationState = "outcome_unknown"
	WorkflowCancellationRefused      WorkflowCancellationState = "refused"
)

type WorkflowProgress struct {
	StepID, TaskID, OperationID string
	State                       wf.State
	Accepted, CancelRequested   bool
	Delivery                    WorkflowDeliveryState
	Cancellation                WorkflowCancellationState
}
type WorkflowReport struct {
	WorkflowID string
	Steps      []WorkflowProgress
	Started    []string
}
