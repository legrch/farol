package delegation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	control "github.com/legrch/farol/apps/engine/modules/task/contracts/control"
	"github.com/legrch/farol/apps/engine/modules/task/contracts/thread"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// Current is the published selected read of a runtime that is still open. An
// absent or withdrawn runtime refuses before its read is asked.
func Current[H any](runtime *H, state func(*H) (closed bool, read *selection.Service)) *thread.Contract {
	var read *selection.Service
	if runtime != nil {
		if closed, held := state(runtime); !closed {
			read = held
		}
	}
	return thread.New(read)
}

// SelectedReadMethod is the one socket method of a selected Codex read.
const SelectedReadMethod = "task.codex.selected.read"

// HostRead is the trusted launcher's optional selected read of one host. It
// reuses one original Task reader and owns no client, admission, journal or
// native qualification. Normal startup leaves none.
type HostRead struct {
	HostID string
	Reader client.SelectedReader
}

// SocketLease admits one read of a socket: the deadline of its lease and a
// check that the lease still holds.
type SocketLease = func(context.Context) (time.Time, func(context.Context) error, error)

// Methods seals this read to what owner publishes now and serves it over one
// host slot, naming what was sealed. An absent or unsealable read registers no
// method and publishes no selection.
func (h *HostRead) Methods(ctx context.Context, owner peer.SelectedOwner, lease SocketLease) (map[string]envelope.Method, *wire.TaskSelectedCodexReadSelection) {
	if h == nil {
		return nil, nil
	}
	read, err := SealRead(ctx, h.HostID, h.Reader, owner)
	if err != nil {
		return nil, nil
	}
	selected := read.Selection()
	return map[string]envelope.Method{SelectedReadMethod: read.Method(func(ctx context.Context) (peer.SelectedLease, error) {
		deadline, current, err := lease(ctx)
		if err != nil {
			return peer.SelectedLease{}, err
		}
		return peer.SelectedLease{Deadline: deadline, Current: current}, nil
	})}, &selected
}

// SealedRead is one selected Codex read sealed to the publication it was taken
// from. It owns no client, admission, journal or native qualification.
type SealedRead struct {
	fence     *selection.Fence
	selection wire.TaskSelectedCodexReadSelection
}

// SealRead captures the current publication for a host slot. A publication the
// wire cannot name has no read.
func SealRead(ctx context.Context, hostID string, reader client.SelectedReader, owner peer.SelectedOwner) (*SealedRead, error) {
	fence, err := selection.Seal(ctx, hostID, reader, owner)
	if err != nil {
		return nil, err
	}
	published := fence.Published()
	value := wire.TaskSelectedCodexReadSelection{Binding: sealedBinding(published.Binding), Reference: wire.TaskCodexReadSelection{ThreadId: published.Reference.ThreadID, TurnId: published.Reference.TurnID}}
	if envelope.ValidateValue("TaskSelectedCodexReadSelection", value) != nil || value.Binding.Provider != "codex" {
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
func (r *SealedRead) Method(admit peer.SelectedAdmission) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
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
		if envelope.ValidateValue("TaskSelectedCodexReadResponse", value) != nil {
			return SelectedOutcome(task.ErrUnknown)
		}
		return WireOutcome("TaskSelectedCodexReadResponse", value)
	}}
}
