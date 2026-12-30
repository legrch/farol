package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Bound reports a native workspace present to mutate in.
func (w workspaceHandle) Bound() bool { return w.w != nil && w.w.native != nil }

// workspaceHandle is the workspace of one fixture file mutation inside the
// run's scratch. It borrows the run's existing handles and keeps the new
// published handle before the ordinary mutation engine saves its terminal
// result. It is lifetime-local to that one mutation; every copy is the same
// workspace.
type workspaceHandle struct{ w *boundWorkspace }

var _ store.MutableWorkspace = workspaceHandle{}

type boundWorkspace struct {
	native                 store.ScratchBoundMutableWorkspace
	binding                mutation.ScratchCleanupBinding
	directory              store.ScratchDirectoryCustody
	previous               store.ScratchFileCustody
	expected               *mutation.DirectoryIdentity
	published              mutation.DirectoryIdentity
	custody                store.ScratchFileCustody
	previousCloseAttempted bool
	attempted              bool
	unavailable            func() error
}

// Binding is the scratch the workspace is bound to.
func (w workspaceHandle) Binding() mutation.ScratchCleanupBinding {
	if w.w == nil {
		return mutation.ScratchCleanupBinding{}
	}
	return w.w.binding
}

func (w workspaceHandle) refusal() error {
	if w.w == nil || w.w.unavailable == nil {
		return ErrUnavailable
	}
	return w.w.unavailable()
}

// Mutate executes the one native file mutation in the bound scratch with
// the directory custody, and for an edit the previous file's custody and
// identity. A result without a held published file, or a previous file
// whose close is lost, is an unknown outcome.
func (w workspaceHandle) Mutate(ctx context.Context, request store.MutationRequest) (*store.MutationReceipt, error) {
	s := w.w
	if s == nil || s.native == nil || s.directory == nil || request.ScratchParent != nil || request.ScratchDirectoryHold != nil || request.ScratchExpectedFile != nil || request.ScratchPreviousFile != nil || request.HoldScratchFile || s.attempted {
		return nil, w.refusal()
	}
	if s.directory.Check(s.binding.Directory) != nil || (s.expected == nil) != (s.previous == nil) {
		return nil, w.refusal()
	}
	request.ScratchDirectoryHold = s.directory
	request.HoldScratchFile = true
	if s.expected != nil {
		copy := *s.expected
		if !copy.Valid() || s.previous.Check(copy) != nil {
			return nil, w.refusal()
		}
		request.ScratchExpectedFile = &copy
		request.ScratchPreviousFile = s.previous
	}
	s.attempted = true
	out, err := s.native.MutateScratch(ctx, request, s.binding)
	if out != nil && out.ScratchFileHold != nil {
		s.custody, s.published = out.ScratchFileHold, out.ScratchFile
		out.ScratchFileHold = nil
	}
	if err != nil {
		return nil, err
	}
	if out == nil || s.custody == nil || !s.published.Valid() || s.custody.Check(s.published) != nil {
		return nil, authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace")
	}
	if s.previous != nil {
		s.previousCloseAttempted = true
		if err := s.previous.Close(); err != nil {
			return nil, authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace")
		}
	}
	return out, nil
}
