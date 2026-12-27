//go:build darwin || linux

package codex

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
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
		return task.Root{}, task.ErrIdentity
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
		return task.ErrIdentity
	}
	if _, err := f.Measure(root.GitCommonDirectory); err != nil {
		return task.ErrIdentity
	}
	common, err := gitCommon(ctx, root)
	if err != nil || common != root.GitCommonDirectory {
		return task.ErrIdentity
	}
	return nil
}
