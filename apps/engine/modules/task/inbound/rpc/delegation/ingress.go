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
		return profilesvc.Refuse("TASK_INPUT_INVALID")
	}
	return nil
}

// NewIngress only captures value inputs. It never opens storage, connects, observes,
// admits or qualifies a host.
func NewIngress(in Selected) (*Ingress, error) {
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

// Control lets the profile route a later effect to this same selection.
func (g *Ingress) Control() *controlct.Contract { return g.control }

// failure keeps the code of the contract that refused, and names no other error.
func failure(err error) error {
	var c *controlct.Failure
	var o *observationct.Failure
	var a *admissionct.Failure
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
	default:
		if own, ok := refusalCode(err); ok {
			code = own
		}
	}
	return &Failure{Code: code}
}
