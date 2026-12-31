//go:build darwin || linux

package codex

import (
	"context"
	"path/filepath"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Folders measures the folders of a route before it is approved, by the same
// rules by which they are measured again before every use of it.
type Folders struct{}

var _ client.CodexFolders = Folders{}

// Measure answers a directory that is no link and is reached through none.
func (Folders) Measure(path string) (task.Root, error) {
	st, n, err := metadata(path)
	if err != nil || !st.IsDir() {
		return task.Root{}, domain.ErrIdentity
	}
	return task.Root{Path: path, Device: strconv.FormatUint(uint64(n.Dev), 10), Inode: strconv.FormatUint(n.Ino, 10)}, nil
}

// Shares holds while the folder is the measured one and Git keeps its history in
// the common directory that it names.
func (f Folders) Shares(ctx context.Context, root task.Root) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	now, err := f.Measure(root.Path)
	if err != nil || now.Device != root.Device || now.Inode != root.Inode {
		return domain.ErrIdentity
	}
	if _, err := f.Measure(root.GitCommonDirectory); err != nil {
		return domain.ErrIdentity
	}
	common, err := gitCommon(ctx, root)
	if err != nil || common != root.GitCommonDirectory {
		return domain.ErrIdentity
	}
	return nil
}

// Repository is a folder that Git keeps in its own .git directory and whose HEAD
// names a commit: no linked worktree, submodule or bare repository. That the
// commit's object is there is not read; a Codex turn fails by itself where it is
// missing. Both directories are measured before and after the reading of Git,
// and have to be the same.
func (f Folders) Repository(ctx context.Context, path string) (task.Root, error) {
	root, history, err := f.ordinary(path)
	if err != nil {
		return task.Root{}, domain.ErrAgentProject
	}
	// The reading names no commit unless the common directory is that .git.
	if _, err := gitHead(ctx, root); err != nil {
		if ended := ctx.Err(); ended != nil {
			return task.Root{}, ended
		}
		return task.Root{}, domain.ErrAgentProject
	}
	if after, kept, err := f.ordinary(path); err != nil || after != root || kept != history {
		return task.Root{}, domain.ErrAgentProject
	}
	return root, nil
}

// ordinary measures a folder and the .git directory inside it.
func (f Folders) ordinary(path string) (root, history task.Root, err error) {
	if root, err = f.Measure(path); err != nil {
		return task.Root{}, task.Root{}, err
	}
	root.GitCommonDirectory = filepath.Join(root.Path, ".git")
	if history, err = f.Measure(root.GitCommonDirectory); err != nil {
		return task.Root{}, task.Root{}, err
	}
	return root, history, nil
}
