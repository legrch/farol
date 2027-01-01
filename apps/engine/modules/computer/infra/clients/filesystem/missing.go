package filesystem

import (
	"context"
	"errors"
	"syscall"
)

// Missing counts only the two errors that say there is no such file.
func (c Codex) Missing(ctx context.Context, path string) bool {
	_, err := c.look(ctx, path)
	return errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR)
}
