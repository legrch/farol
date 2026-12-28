// Package thread publishes a read-only, exact native thread/turn surface.
// Selection is trusted composition, never request-supplied authority. Provider
// history and retained Task-journal results remain independent evidence.
package thread

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
)

// Selection uses independent consumer DTOs. Physical roots, profile, host,
// project, writer, model/effort and the exact thread/turn are all immutable.
type Selection struct {
	Binding   control.Binding
	Reference control.Reference
}

// Request cannot select paths, sockets, projects, models, threads or turns.
type Request struct{ IncludeResult bool }

type Response struct {
	Selection      Selection
	Lifecycle      control.Lifecycle
	Text           string
	Source         string
	Snapshot       string
	Retained       bool
	ResultEvidence string
}

type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

// Reader exposes no adoption, admission, dispatch, delivery or active control.
// Provider readers return Retained=false. For retained results, use the existing
// observation.Contract on the SAME owning Task service and exact dispatch.
type Reader interface {
	Read(context.Context, Request) (*Response, error)
}

// ReaderFunc serves a Reader from one function.
type ReaderFunc func(context.Context, Request) (*Response, error)

func (f ReaderFunc) Read(ctx context.Context, in Request) (*Response, error) { return f(ctx, in) }

// Classify names the public code of a failed selected read. A code the reader
// already published passes through; an unrecognized failure stays unknown.
func Classify(err error) *Failure {
	var failure *Failure
	if errors.As(err, &failure) {
		return failure
	}
	code := "TASK_OBSERVATION_UNKNOWN"
	switch {
	case errors.Is(err, task.ErrIdentity):
		code = "TASK_IDENTITY_MISMATCH"
	case errors.Is(err, task.ErrState):
		code = "TASK_STATE_REFUSED"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		code = "TASK_REQUEST_CANCELLED"
	case errors.Is(err, task.ErrInvalid):
		code = "TASK_INPUT_INVALID"
	case errors.Is(err, task.ErrUnavailable), errors.Is(err, task.ErrUnsupported):
		code = "TASK_UNAVAILABLE"
	}
	return &Failure{Code: code}
}

// selected is what this contract asks of the owning Task read service.
type selected interface {
	Read(context.Context, selection.ReadQuery) (*selection.ReadResult, error)
}

// Contract publishes the owning Task read service; it adds no lifecycle.
type Contract struct{ service selected }

// New publishes service. A nil service refuses every read as unavailable.
func New(service selected) *Contract { return &Contract{service: service} }

func (c *Contract) Read(ctx context.Context, request Request) (*Response, error) {
	service := c.service
	if service == nil {
		// The nil service owns the refusal of an absent selection.
		service = (*selection.Service)(nil)
	}
	result, err := service.Read(ctx, selection.ReadQuery{IncludeResult: request.IncludeResult})
	if err != nil {
		return nil, Classify(err)
	}
	if result == nil {
		return nil, nil
	}
	return response(result.Thread), nil
}

func response(t client.SelectedThread) *Response {
	root := func(r task.Root) control.Root {
		return control.Root{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
	}
	b, r := t.Binding, t.Reference
	return &Response{
		Selection: Selection{
			Binding: control.Binding{Provider: control.Provider(b.Provider), ProfileID: b.ProfileID, HostID: b.HostID,
				ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, Project: root(b.Project), Writer: root(b.Writer),
				ModelAlias: b.ModelAlias, Model: b.Model, Effort: b.Effort, ConfigDigest: b.ConfigDigest},
			Reference: control.Reference{SessionID: r.SessionID, ThreadID: r.ThreadID, TurnID: r.TurnID, InvocationID: r.InvocationID},
		},
		Lifecycle: control.Lifecycle(t.Lifecycle), Text: t.Text, Source: t.Source, Snapshot: t.Snapshot,
		Retained: t.Retained, ResultEvidence: t.ResultEvidence,
	}
}

var _ Reader = (*Contract)(nil)
