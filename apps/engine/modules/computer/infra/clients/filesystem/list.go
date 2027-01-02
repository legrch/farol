package filesystem

import (
	"context"
	"io"
	"os"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
	"golang.org/x/text/cases"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
	"github.com/legrch/farol/pkg/descriptor"
)

// List returns visible regular files and directories. Omitted names are not
// evidence of absence: denied paths, links and unsupported types are excluded.
func (w *Client) List(ctx context.Context, request clientport.ListParams) (*clientport.ListResult, error) {
	if err := walk.Cancelled(ctx); err != nil {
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
	if p.Denies(parts) || p.Exact != nil {
		return nil, walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	root, binding, err := walk.OpenedRoot(request.Workspace)
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	fd, err := walk.Walk(root, parts)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "workspace-directory")
	defer file.Close()
	before, err := descriptor.Stat(fd)
	if err != nil {
		return nil, walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	names, overflow, err := boundedNames(ctx, file)
	if err != nil {
		return nil, err
	}
	if overflow {
		names = nil
	}
	folder := cases.Fold()
	sort.Slice(names, func(i, j int) bool {
		a, b := folder.String(names[i]), folder.String(names[j])
		if a == b {
			return names[i] < names[j]
		}
		return a < b
	})
	binding.RelativePath = "."
	if len(parts) != 0 {
		binding.RelativePath = strings.Join(parts, "/")
	}
	result := &clientport.ListResult{
		Entries:   make([]string, 0),
		Truncated: overflow,
		Binding:   binding,
	}
	for _, name := range names {
		if _, err := walk.Components(name, false, false); err != nil || strings.Contains(name, "/") {
			result.Unshown.Unnamed++
			continue
		}
		target := append(append([]string{}, parts...), name)
		if p.Denies(target) {
			continue
		}
		var child unix.Stat_t
		if err := unix.Fstatat(fd, name, &child, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil, walk.Refusal("WORKSPACE_RACE_DETECTED")
		}
		switch child.Mode & unix.S_IFMT {
		case unix.S_IFDIR:
			name += "/"
		case unix.S_IFREG:
			if child.Nlink != 1 {
				result.Unshown.HardLinks++
				continue
			}
		case unix.S_IFLNK:
			result.Unshown.Links++
			continue
		default:
			result.Unshown.Special++
			continue
		}
		if len(result.Entries) == workspace.ListLimit {
			result.Truncated = true
			break
		}
		result.Entries = append(result.Entries, name)
	}
	if w.afterRead != nil {
		w.afterRead()
	}
	after, err := descriptor.Stat(fd)
	if err != nil || !walk.Stable(before, after) {
		return nil, walk.Refusal("WORKSPACE_RACE_DETECTED")
	}
	if err := walk.RecheckBinding(request.Workspace, binding); err != nil {
		return nil, err
	}
	if err := walk.Cancelled(ctx); err != nil {
		return nil, err
	}
	return result, nil
}

type nameReader interface {
	Readdirnames(int) ([]string, error)
}

func boundedNames(ctx context.Context, reader nameReader) ([]string, bool, error) {
	names := make([]string, 0)
	overflow := false
	for {
		if err := walk.Cancelled(ctx); err != nil {
			return nil, false, err
		}
		batch, err := reader.Readdirnames(1000)
		remaining := 100000 - len(names)
		if len(batch) > remaining {
			names = append(names, batch[:remaining]...)
			overflow = true
			break
		}
		names = append(names, batch...)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false, walk.Refusal("WORKSPACE_PATH_REFUSED")
		}
	}
	if overflow {
		return nil, true, nil
	}
	return names, false, nil
}
