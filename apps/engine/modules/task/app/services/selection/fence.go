package selection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Fence holds one selected read to the publication and reader it was sealed to.
type Fence struct {
	published peer.SelectedPublication
	reader    client.SelectedReader
	owner     peer.SelectedOwner
}

// Seal captures the current publication for the named host slot. Only the Codex
// slot has a selected read.
func Seal(ctx context.Context, hostID string, reader client.SelectedReader, owner peer.SelectedOwner) (*Fence, error) {
	if reader == nil || hostID != "codex" {
		return nil, task.ErrUnavailable
	}
	published, err := owner(ctx)
	if err != nil {
		return nil, err
	}
	published.Binding.HostID = hostID
	return &Fence{published: published, reader: reader, owner: owner}, nil
}

// Published is the sealed publication, with the host slot it was sealed for.
func (f *Fence) Published() peer.SelectedPublication { return f.published }

// current compares the whole grant and the exact pair, then the lease.
func (f *Fence) current(ctx context.Context, lease peer.SelectedLease) error {
	now, err := f.owner(ctx)
	if err != nil || now.Authority != f.published.Authority || now.Reference != f.published.Reference {
		return task.ErrUnavailable
	}
	return lease.Current(ctx)
}

// Read asks the sealed reader once, between two checks of the publication and
// lease. An answer that does not match the seal or itself proves nothing.
func (f *Fence) Read(ctx context.Context, lease peer.SelectedLease, includeResult bool) (*codex.SelectedThread, error) {
	if err := f.current(ctx, lease); err != nil {
		return nil, task.ErrUnavailable
	}
	out, err := f.reader.ReadSelected(ctx, includeResult)
	if err != nil {
		return nil, err
	}
	if err = f.current(ctx, lease); err != nil {
		return nil, task.ErrUnavailable
	}
	if out == nil {
		return nil, task.ErrUnknown
	}
	completed := out.Lifecycle == task.Completed
	if out.Binding != f.published.Binding || out.Reference != f.published.Reference || out.Retained || (!includeResult && out.Text != "") ||
		(!completed && (out.Text != "" || out.ResultEvidence != "")) || (completed && out.ResultEvidence != "provider_history") {
		return nil, task.ErrUnknown
	}
	return out, nil
}
