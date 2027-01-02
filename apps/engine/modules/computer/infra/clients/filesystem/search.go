package filesystem

import (
	"context"
	"time"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/scan"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
	"github.com/legrch/farol/pkg/descriptor"
)

var _ clientport.Files = (*Client)(nil)

// Search is descriptor-bound, with the active helper's file/scan/result bounds.
// It searches LF-delimited UTF-8 lines and returns workspace-relative paths.
// Result flags are independent: neither an empty nor a partial result proves
// absence. Like List/Read, this is not an atomic snapshot of the whole tree.
func (w *Client) Search(ctx context.Context, request clientport.SearchParams) (*clientport.SearchResult, error) {
	if err := walk.Cancelled(ctx); err != nil {
		return nil, err
	}
	expression, err := scan.SearchExpression(request.Pattern)
	if err != nil {
		return nil, err
	}
	parts, err := walk.Components(request.RelativePath, false, true)
	if err != nil {
		return nil, err
	}
	p, err := w.parsePolicy(request.Workspace)
	if err != nil {
		return nil, err
	}
	if p.Denies(parts) {
		return nil, walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	// The wait holds nothing of the workspace, and the search's own time starts
	// after it.
	leave, end, err := w.searches.Enter(ctx)
	if err != nil {
		return nil, err
	}
	defer leave()
	root, binding, err := walk.OpenedRoot(request.Workspace)
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	binding.RelativePath = request.RelativePath
	// A search that waited has less than its own time left of its lease.
	deadline := time.Now().Add(scan.SearchTime)
	if !end.IsZero() && end.Before(deadline) {
		deadline = end
	}
	search := scan.Search{
		Ctx:      ctx,
		Deadline: deadline,
		// Read at each file, so that a hook may take itself off.
		AfterRead: func() {
			if w.afterRead != nil {
				w.afterRead()
			}
		},
		Root:       root,
		Policy:     p,
		Expression: expression,
		Result: &clientport.SearchResult{
			Binding: binding,
			Matches: make([]workspace.Match, 0),
		},
	}
	if len(parts) == 0 {
		if p.Exact != nil {
			return nil, walk.Refusal("WORKSPACE_PATH_REFUSED")
		}
		err = search.Directory(root, nil, nil, 0)
	} else {
		parent, openErr := walk.Walk(root, parts[:len(parts)-1])
		if openErr != nil {
			return nil, openErr
		}
		defer unix.Close(parent)
		var listed unix.Stat_t
		if err := unix.Fstatat(parent, parts[len(parts)-1], &listed, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil, walk.OpenError(err)
		}
		if listed.Mode&unix.S_IFMT == unix.S_IFDIR {
			if p.Exact != nil {
				return nil, walk.Refusal("WORKSPACE_PATH_REFUSED")
			}
			// Load root-to-parent ignore rules, as the native helper does. Explicit
			// directory selection bypasses ignore on that directory, not its children.
			rules, ruleErr := search.AncestorRules(parts[:len(parts)-1])
			if ruleErr != nil {
				return nil, ruleErr
			}
			child, openErr := walk.Directory(parent, parts[len(parts)-1])
			if openErr != nil {
				return nil, openErr
			}
			opened, statErr := descriptor.Stat(child)
			if statErr != nil || !walk.Stable(listed, opened) {
				unix.Close(child)
				return nil, walk.Refusal("WORKSPACE_RACE_DETECTED")
			}
			err = search.Directory(child, parts, rules, 0)
			unix.Close(child)
		} else {
			before, statErr := descriptor.Stat(parent)
			if statErr != nil {
				return nil, walk.Refusal("WORKSPACE_PATH_REFUSED")
			}
			if !p.PermitsFile(request.RelativePath) {
				return nil, walk.Refusal("WORKSPACE_PATH_REFUSED")
			}
			err = search.File(parent, parts[len(parts)-1], request.RelativePath, true)
			if err == nil {
				err = search.RecheckDirectory(parent, parts[:len(parts)-1], before)
			}
		}
	}
	if err != nil {
		if rootErr := walk.RecheckBinding(request.Workspace, binding); rootErr != nil {
			return nil, rootErr
		}
		return nil, err
	}
	if err := walk.RecheckBinding(request.Workspace, binding); err != nil {
		return nil, err
	}
	if err := walk.Cancelled(ctx); err != nil {
		return nil, err
	}
	return search.Result, nil
}
