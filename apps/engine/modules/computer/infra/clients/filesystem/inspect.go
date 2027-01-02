package filesystem

import (
	"context"
	"strings"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
	"github.com/legrch/farol/pkg/descriptor"
)

// Inspect verifies the selected directory through no-follow descriptors. Child
// churn does not change access. A replaced directory or root still refuses.
func (w *Client) Inspect(ctx context.Context, request clientport.ListParams) (*clientport.DirectoryBinding, error) {
	if err := walk.Cancelled(ctx); err != nil {
		return nil, err
	}
	parts, err := walk.Components(request.RelativePath, false, true)
	if err != nil {
		return nil, err
	}
	policy, err := w.parsePolicy(request.Workspace)
	if err != nil {
		return nil, err
	}
	if policy.Denies(parts) || policy.Exact != nil {
		return nil, walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	root, binding, err := walk.OpenedRoot(request.Workspace)
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	selected, err := walk.Walk(root, parts)
	if err != nil {
		return nil, err
	}
	defer unix.Close(selected)
	before, err := descriptor.Stat(selected)
	if err != nil {
		return nil, walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	if w.afterRead != nil {
		w.afterRead()
	}
	checked, err := walk.Walk(root, parts)
	if err != nil {
		return nil, err
	}
	defer unix.Close(checked)
	after, err := descriptor.Stat(checked)
	if err != nil || !descriptor.Same(before, after) || before.Mode != after.Mode {
		return nil, walk.Refusal("WORKSPACE_ROOT_CHANGED")
	}
	if err := walk.RecheckBinding(request.Workspace, binding); err != nil {
		return nil, err
	}
	if err := walk.Cancelled(ctx); err != nil {
		return nil, err
	}
	binding.RelativePath = "."
	if len(parts) != 0 {
		binding.RelativePath = strings.Join(parts, "/")
	}
	return binding, nil
}
