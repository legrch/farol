package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type boundHold struct {
	closed   int
	closeErr error
}

func (h *boundHold) Check(mutation.DirectoryIdentity) error {
	if h.closed != 0 {
		return errors.New("closed")
	}
	return nil
}
func (h *boundHold) Close() error { h.closed++; return h.closeErr }

type boundNative struct {
	result  *store.MutationReceipt
	err     error
	calls   int
	request store.MutationRequest
}

func (n *boundNative) MutateScratch(_ context.Context, r store.MutationRequest, _ mutation.ScratchCleanupBinding) (*store.MutationReceipt, error) {
	n.calls++
	n.request = r
	return n.result, n.err
}

func TestBoundWorkspaceRetainsPublishedCustody(t *testing.T) {
	binding := boundBinding(t)
	published := mutation.DirectoryIdentity{Device: "1", Inode: "20"}
	for _, mode := range []string{"write", "edit", "old close unknown", "native unknown", "missing new handle"} {
		t.Run(mode, func(t *testing.T) {
			directory, previous, current := &boundHold{}, &boundHold{}, &boundHold{}
			native := &boundNative{result: &store.MutationReceipt{ScratchFile: published, ScratchFileHold: current}}
			s := &boundWorkspace{native: native, binding: binding, directory: directory, unavailable: storeUnavailable}
			w := workspaceHandle{w: s}
			if mode == "edit" || mode == "old close unknown" {
				s.previous, s.expected = previous, &published
			}
			if mode == "old close unknown" {
				previous.closeErr = errors.New("lost close")
			}
			if mode == "native unknown" {
				native.err = errors.New("lost result")
			}
			if mode == "missing new handle" {
				native.result.ScratchFileHold = nil
			}
			out, err := w.Mutate(context.Background(), store.MutationRequest{})
			if native.calls != 1 || native.request.ScratchDirectoryHold != directory || !native.request.HoldScratchFile {
				t.Fatal("custody not forwarded")
			}
			if mode == "write" || mode == "edit" {
				if err != nil || out == nil || out.ScratchFileHold != nil || s.custody != current || s.published != published {
					t.Fatal("new handle not retained", out, err)
				}
			} else if err == nil || out != nil {
				t.Fatal("uncertainty accepted", out, err)
			}
			if mode == "edit" || mode == "old close unknown" {
				if previous.closed != 1 || !s.previousCloseAttempted || native.request.ScratchPreviousFile != previous {
					t.Fatal("old handle not settled once")
				}
			} else if previous.closed != 0 {
				t.Fatal("unowned old handle closed")
			}
			if mode == "native unknown" && s.custody != current {
				t.Fatal("receipt plus error lost new handle")
			}
			if _, err := w.Mutate(context.Background(), store.MutationRequest{}); err == nil || native.calls != 1 {
				t.Fatal("native mutation repeated")
			}
		})
	}
}

// boundBinding is a scratch binding at the harness's directory identity.
func boundBinding(*testing.T) mutation.ScratchCleanupBinding {
	return mutation.ScratchCleanupBinding{Directory: identity}
}

func TestBoundWorkspaceRefusesWhatItDoesNotOwn(t *testing.T) {
	var zero workspaceHandle
	if _, err := zero.Mutate(context.Background(), store.MutationRequest{}); !errors.Is(err, ErrUnavailable) || zero.Bound() || zero.Binding().Valid() {
		t.Fatal("zero workspace")
	}
	expected := identity
	for name, edit := range map[string]func(*boundWorkspace, *store.MutationRequest){
		"no directory":       func(s *boundWorkspace, _ *store.MutationRequest) { s.directory = nil },
		"caller's directory": func(_ *boundWorkspace, r *store.MutationRequest) { r.ScratchDirectoryHold = &boundHold{} },
		"caller's hold":      func(_ *boundWorkspace, r *store.MutationRequest) { r.HoldScratchFile = true },
		"caller's parent":    func(_ *boundWorkspace, r *store.MutationRequest) { r.ScratchParent = &mutation.ScratchCleanupBinding{} },
		"lost directory":     func(s *boundWorkspace, _ *store.MutationRequest) { s.directory = &boundHold{closed: 1} },
		"half an edit":       func(s *boundWorkspace, _ *store.MutationRequest) { s.expected = &expected },
		"lost previous": func(s *boundWorkspace, _ *store.MutationRequest) {
			s.expected, s.previous = &expected, &boundHold{closed: 1}
		},
	} {
		native := &boundNative{}
		s := &boundWorkspace{native: native, binding: boundBinding(t), directory: &boundHold{}, unavailable: storeUnavailable}
		request := store.MutationRequest{}
		edit(s, &request)
		if _, err := (workspaceHandle{w: s}).Mutate(context.Background(), request); !errors.Is(err, errStore) || native.calls != 0 || s.attempted {
			t.Fatal(name, err)
		}
	}
}
