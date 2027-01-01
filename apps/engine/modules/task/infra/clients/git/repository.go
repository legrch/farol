//go:build darwin || linux

package git

import (
	"context"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Repository is a folder that Git keeps in its own .git directory and whose HEAD
// names a commit: no linked worktree, submodule or bare repository. That the
// commit's object is there is not read; a Codex turn fails by itself where it is
// missing. Both directories are measured before and after the reading of Git,
// and have to be the same.
func (f Client) Repository(ctx context.Context, path string) (task.Root, error) {
	root, history, err := f.ordinary(path)
	if err != nil {
		return task.Root{}, domain.ErrAgentProject
	}
	// The reading names no commit unless the common directory is that .git.
	if _, err := head(ctx, root); err != nil {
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
func (f Client) ordinary(path string) (root, history task.Root, err error) {
	if root, err = f.Measure(path); err != nil {
		return task.Root{}, task.Root{}, err
	}
	root.GitCommonDirectory = filepath.Join(root.Path, ".git")
	if history, err = f.Measure(root.GitCommonDirectory); err != nil {
		return task.Root{}, task.Root{}, err
	}
	return root, history, nil
}
