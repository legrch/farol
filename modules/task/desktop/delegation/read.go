package delegation

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/app/services/selection"
	control "github.com/legrch/farol/modules/task/contracts/control"
	"github.com/legrch/farol/modules/task/contracts/selectedthread"
	"github.com/legrch/farol/modules/task/domain/task"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// Current is the published selected read of a runtime that is still open. An
// absent or withdrawn runtime refuses before its read is asked.
func Current[H any](runtime *H, state func(*H) (closed bool, read *selection.Service)) *selectedthread.Contract {
	var read *selection.Service
	if runtime != nil {
		if closed, held := state(runtime); !closed {
			read = held
		}
	}
	return selectedthread.New(read)
}

// SealedRead is one selected Codex read sealed to the publication it was taken
// from. It owns no client, admission, journal or native qualification.
type SealedRead struct {
	fence     *selection.Fence
	selection wire.TaskSelectedCodexReadSelection
}

// SealRead captures the current publication for a host slot. A publication the
// wire cannot name has no read.
func SealRead(ctx context.Context, hostID string, reader port.SelectedReader, owner port.SelectedOwner) (*SealedRead, error) {
	fence, err := selection.Seal(ctx, hostID, reader, owner)
	if err != nil {
		return nil, err
	}
	published := fence.Published()
	value := wire.TaskSelectedCodexReadSelection{Binding: sealedBinding(published.Binding), Reference: wire.TaskCodexReadSelection{ThreadId: published.Reference.ThreadID, TurnId: published.Reference.TurnID}}
	if desktop.ValidateValue("TaskSelectedCodexReadSelection", value) != nil || value.Binding.Provider != "codex" {
		return nil, task.ErrUnavailable
	}
	return &SealedRead{fence: fence, selection: value}, nil
}

func sealedBinding(b task.Binding) wire.TaskBinding {
	root := func(r task.Root) control.Root {
		return control.Root{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
	}
	return WireBinding(control.Binding{Provider: control.Provider(b.Provider), ProfileID: b.ProfileID, HostID: b.HostID,
		ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, Project: root(b.Project), Writer: root(b.Writer),
		ModelAlias: b.ModelAlias, Model: b.Model, Effort: b.Effort, ConfigDigest: b.ConfigDigest})
}

// Selection names what the read was sealed to, for the connector to advertise.
func (r *SealedRead) Selection() wire.TaskSelectedCodexReadSelection { return r.selection }

// Method serves the sealed read on one socket. A request chooses only whether
// the result text is included.
func (r *SealedRead) Method(admit port.SelectedAdmission) desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		if ctx == nil || request.OperationID != "" || ipc.ValidateJSON(request.Body) != nil || wire.Validate("TaskSelectedCodexReadRequest", request.Body) != nil {
			return SelectedOutcome(task.ErrInvalid)
		}
		var in wire.TaskSelectedCodexReadRequest
		if json.Unmarshal(request.Body, &in) != nil {
			return SelectedOutcome(task.ErrInvalid)
		}
		// One lease narrows this socket operation. It does not create a Task or
		// Chat parent, and cannot grow after IO.
		lease, err := admit(ctx)
		if err != nil {
			return SelectedOutcome(task.ErrUnavailable)
		}
		readCtx, cancel := context.WithDeadline(ctx, lease.Deadline)
		defer cancel()
		out, err := r.fence.Read(readCtx, lease, in.IncludeResult != nil && *in.IncludeResult)
		if err != nil {
			return SelectedOutcome(err)
		}
		value := wire.TaskSelectedCodexReadResponse{Selection: r.selection, Lifecycle: string(out.Lifecycle), Text: out.Text, Source: out.Source, Snapshot: out.Snapshot, Retained: out.Retained, ResultEvidence: out.ResultEvidence}
		if desktop.ValidateValue("TaskSelectedCodexReadResponse", value) != nil {
			return SelectedOutcome(task.ErrUnknown)
		}
		return WireOutcome("TaskSelectedCodexReadResponse", value)
	}}
}
