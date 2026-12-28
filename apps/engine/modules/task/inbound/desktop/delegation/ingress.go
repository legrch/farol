// Package delegation is the desktop adapter of one selected coding-task turn: it
// parses the task methods, calls the Task contracts and maps their answers.
package delegation

import (
	"context"
	"errors"

	delegationsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/delegation"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	admissionct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/admission"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	observationct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/observation"
)

// These narrow bodies carry no task, provider, model, epoch or grant selection.
// Transport supplies the existing envelope operation ID separately for effects.
type CreateRequest struct {
	Message string `json:"message"`
}
type ContinueRequest struct {
	DispatchID string `json:"dispatchId"`
	Message    string `json:"message"`
}
type ResumeRequest struct {
	DispatchID string `json:"dispatchId"`
	Message    string `json:"message"`
}
type MessageRequest struct {
	DispatchID string `json:"dispatchId"`
	Message    string `json:"message"`
}
type DispatchRequest struct {
	DispatchID string `json:"dispatchId"`
}
type OperationRequest struct {
	OperationID string `json:"operationId"`
}
type Cursor struct {
	StreamID   string `json:"streamId"`
	Generation uint64 `json:"generation"`
	Sequence   uint64 `json:"sequence"`
}
type ObservationRequest struct {
	DispatchID    string `json:"dispatchId"`
	Cursor        Cursor `json:"cursor"`
	Limit         int    `json:"limit"`
	IncludeResult bool   `json:"includeResult"`
}
type DispatchResponse struct {
	TaskID         string              `json:"taskId"`
	DispatchID     string              `json:"dispatchId"`
	Reference      controlct.Reference `json:"reference"`
	Lifecycle      controlct.Lifecycle `json:"lifecycle"`
	Pending        bool                `json:"pending"`
	Retained       bool                `json:"retained"`
	Text           string              `json:"text,omitempty"`
	ResultEvidence string              `json:"resultEvidence,omitempty"`
	Delivery       string              `json:"delivery"`
}

// Failure is the refusal of the profile lifetime: a turn is selected inside it, so
// a refusal keeps its code and type through this adapter.
type Failure = profilesvc.Failure

// Selected is what trusted composition chose for one turn: the contracts of one
// built runtime and the values no request can supply.
type Selected struct {
	Admission   *admissionct.Contract
	Control     *controlct.Contract
	Observation *observationct.Contract
	Scope       task.CurrentBinding
	Binding     task.Binding
	Parent      controlct.Parent
}

// Ingress is one trusted selected turn facade. Root still owns the original
// client, journal and ONE Owner; no request can select another lifetime.
type Ingress struct {
	admission   *admissionct.Contract
	control     *controlct.Contract
	observation *observationct.Contract
	judge       *delegationsvc.Service
	scope       task.CurrentBinding
	binding     controlct.Binding
	selection   controlct.Selection
	parent      controlct.Parent
}

// CheckParent lets composition refuse an unusable initiating turn before it
// builds a runtime.
func CheckParent(parent controlct.Parent) error {
	if !task.ID(parent.ThreadID) || !task.ID(parent.TurnID) {
		return &Failure{Code: "TASK_INPUT_INVALID"}
	}
	return nil
}

// New only captures value inputs. It never opens storage, connects, observes,
// admits or qualifies a host.
func New(in Selected) (*Ingress, error) {
	if err := CheckParent(in.Parent); err != nil {
		return nil, err
	}
	selected := in.Binding
	root := func(r task.Root) controlct.Root {
		return controlct.Root{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
	}
	return &Ingress{
		admission:   in.Admission,
		control:     in.Control,
		observation: in.Observation,
		judge:       delegationsvc.New(in.Scope),
		scope:       in.Scope,
		binding:     controlct.Binding{Provider: controlct.Provider(selected.Provider), ProfileID: selected.ProfileID, HostID: selected.HostID, ProjectID: selected.ProjectID, WorkspaceID: selected.WorkspaceID, Project: root(selected.Project), Writer: root(selected.Writer), ModelAlias: selected.ModelAlias, Model: selected.Model, Effort: selected.Effort, ConfigDigest: selected.ConfigDigest},
		selection:   controlct.Selection{Provider: controlct.Provider(selected.Provider), ProjectID: selected.ProjectID, WorkspaceID: selected.WorkspaceID, ModelAlias: selected.ModelAlias, Effort: selected.Effort},
		parent:      in.Parent,
	}, nil
}

// Control lets the profile route a later effect to this same selection, and
// Scope names the turn it was selected for.
func (g *Ingress) Scope() task.CurrentBinding   { return g.scope }
func (g *Ingress) Control() *controlct.Contract { return g.control }

func refusal(err error) error {
	var c *controlct.Failure
	var o *observationct.Failure
	var a *admissionct.Failure
	var own *Failure
	code := "TASK_OUTCOME_UNKNOWN"
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		code = "TASK_REQUEST_CANCELLED"
	case errors.As(err, &c):
		code = c.Code
	case errors.As(err, &o):
		code = o.Code
	case errors.As(err, &a):
		code = a.Code
	case errors.As(err, &own):
		code = own.Code
	}
	return &Failure{Code: code}
}
func (g *Ingress) ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return refusal(err)
	}
	if g == nil || g.control == nil || g.observation == nil || g.admission == nil {
		return &Failure{Code: "TASK_UNAVAILABLE"}
	}
	return nil
}
func (g *Ingress) selectedAdmission(ctx context.Context, requireActive bool) error {
	err := g.admission.WithCurrent(ctx, func(b *admissionct.Binding) error {
		var current *task.CurrentBinding
		if b != nil {
			current = &task.CurrentBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}
		}
		_, err := g.judge.Admit(ctx, delegationsvc.AdmitQuery{Current: current, Active: requireActive})
		switch {
		case errors.Is(err, task.ErrState):
			return &Failure{Code: "TASK_STATE_REFUSED"}
		case errors.Is(err, task.ErrIdentity):
			return &Failure{Code: "TASK_IDENTITY_MISMATCH"}
		}
		return err
	})
	if err != nil {
		var own *Failure
		if errors.As(err, &own) {
			return own
		}
		return refusal(err)
	}
	return nil
}

func (g *Ingress) Resolve(ctx context.Context) (*controlct.ResolveResponse, error) {
	if err := g.ready(ctx); err != nil {
		return nil, err
	}
	if err := g.selectedAdmission(ctx, false); err != nil {
		return nil, err
	}
	out, err := g.control.Resolve(ctx, controlct.ResolveRequest{Selection: g.selection})
	if err != nil {
		return nil, refusal(err)
	}
	if out.Binding != g.binding {
		return nil, &Failure{Code: "TASK_IDENTITY_MISMATCH"}
	}
	return out, nil
}
func (g *Ingress) Create(ctx context.Context, operationID string, req CreateRequest) (*controlct.MutationResponse, error) {
	if err := g.ready(ctx); err != nil {
		return nil, err
	}
	if err := g.selectedAdmission(ctx, false); err != nil {
		return nil, err
	}
	out, err := g.control.Create(ctx, controlct.CreateRequest{OperationID: operationID, TaskID: g.scope.TaskID, Message: req.Message, Selection: g.selection, Parent: g.parent})
	if err != nil {
		return nil, refusal(err)
	}
	return out, nil
}
func (g *Ingress) Continue(ctx context.Context, operationID string, req ContinueRequest) (*controlct.MutationResponse, error) {
	if err := g.ready(ctx); err != nil {
		return nil, err
	}
	if err := g.selectedAdmission(ctx, false); err != nil {
		return nil, err
	}
	out, err := g.control.ContinueExact(ctx, controlct.ContinueExactRequest{OperationID: operationID, TaskID: g.scope.TaskID, Message: req.Message, ExpectedDispatchID: req.DispatchID})
	if err != nil {
		return nil, refusal(err)
	}
	return out, nil
}

// Resume selects the exact terminal Claude dispatch. The Task owner guards
// that parent in the same journal CAS; the body cannot choose a provider session.
func (g *Ingress) Resume(ctx context.Context, operationID string, req ResumeRequest) (*controlct.MutationResponse, error) {
	if err := g.ready(ctx); err != nil {
		return nil, err
	}
	if err := g.selectedAdmission(ctx, false); err != nil {
		return nil, err
	}
	out, err := g.control.ResumeExact(ctx, controlct.ResumeExactRequest{OperationID: operationID, TaskID: g.scope.TaskID, Message: req.Message, ExpectedDispatchID: req.DispatchID})
	if err != nil {
		return nil, refusal(err)
	}
	return out, nil
}

// Message targets this selected active dispatch through the original owner.
// The service owns replay/UNKNOWN fences; no read refreshes admission here.
func (g *Ingress) Message(ctx context.Context, operationID string, req MessageRequest) (*controlct.MutationResponse, error) {
	if err := g.ready(ctx); err != nil {
		return nil, err
	}
	if err := g.selectedAdmission(ctx, false); err != nil {
		return nil, err
	}
	out, err := g.control.MessageExact(ctx, controlct.MessageExactRequest{OperationID: operationID, TaskID: g.scope.TaskID, Message: req.Message, ExpectedDispatchID: req.DispatchID})
	if err != nil {
		return nil, refusal(err)
	}
	return out, nil
}

// Observe explicitly polls only the current selected Task. Exact dispatch reads
// below never call this method, poll a provider or settle an unknown mutation.
func (g *Ingress) Observe(ctx context.Context) (*controlct.StatusResponse, error) {
	if err := g.ready(ctx); err != nil {
		return nil, err
	}
	if err := g.selectedAdmission(ctx, true); err != nil {
		return nil, err
	}
	out, err := g.control.Status(ctx, controlct.TaskRequest{TaskID: g.scope.TaskID})
	if err != nil {
		return nil, refusal(err)
	}
	if out.TaskID != g.scope.TaskID || out.Binding != g.binding {
		return nil, &Failure{Code: "TASK_IDENTITY_MISMATCH"}
	}
	// A known terminal observation may close this admission. A different active
	// turn is never returned as if it belonged to this selected facade.
	if err := g.selectedAdmission(ctx, false); err != nil {
		return nil, err
	}
	return out, nil
}
func (g *Ingress) Observation(ctx context.Context, req ObservationRequest) (*observationct.Response, error) {
	if err := g.ready(ctx); err != nil {
		return nil, err
	}
	limit := req.Limit
	if limit == 0 {
		limit = 32
	}
	out, err := g.observation.Read(ctx, observationct.Request{TaskID: g.scope.TaskID, DispatchID: req.DispatchID, Cursor: observationct.Cursor{StreamID: req.Cursor.StreamID, Generation: req.Cursor.Generation, Sequence: req.Cursor.Sequence}, Limit: limit, IncludeResult: req.IncludeResult})
	if err != nil {
		return nil, refusal(err)
	}
	if out.TaskID != g.scope.TaskID || out.DispatchID != req.DispatchID {
		return nil, &Failure{Code: "TASK_IDENTITY_MISMATCH"}
	}
	return out, nil
}
func (g *Ingress) dispatch(ctx context.Context, req DispatchRequest, includeResult bool) (*DispatchResponse, error) {
	out, err := g.Observation(ctx, ObservationRequest{DispatchID: req.DispatchID, Limit: 1, IncludeResult: includeResult})
	if err != nil {
		return nil, err
	}
	lifecycle := controlct.Lifecycle(out.Lifecycle)
	switch lifecycle {
	case controlct.Unknown, controlct.Running, controlct.Completed, controlct.Failed, controlct.Interrupted, controlct.NeedsInput, controlct.Refused:
	default:
		return nil, &Failure{Code: "TASK_OUTCOME_UNKNOWN"}
	}
	return &DispatchResponse{TaskID: out.TaskID, DispatchID: out.DispatchID, Reference: controlct.Reference{SessionID: out.Reference.SessionID, ThreadID: out.Reference.ThreadID, TurnID: out.Reference.TurnID, InvocationID: out.Reference.InvocationID}, Lifecycle: lifecycle, Pending: out.Pending, Retained: out.Retained, Text: out.Result, ResultEvidence: out.ResultEvidence, Delivery: out.Delivery}, nil
}
func (g *Ingress) Status(ctx context.Context, req DispatchRequest) (*DispatchResponse, error) {
	return g.dispatch(ctx, req, false)
}
func (g *Ingress) Result(ctx context.Context, req DispatchRequest) (*DispatchResponse, error) {
	return g.dispatch(ctx, req, true)
}
func (g *Ingress) Operation(ctx context.Context, req OperationRequest) (*controlct.OperationResponse, error) {
	if err := g.ready(ctx); err != nil {
		return nil, err
	}
	out, err := g.control.Operation(ctx, controlct.OperationRequest{OperationID: req.OperationID})
	if err != nil {
		return nil, refusal(err)
	}
	if out.TaskID != g.scope.TaskID {
		return nil, &Failure{Code: "TASK_IDENTITY_MISMATCH"}
	}
	return out, nil
}
