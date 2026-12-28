package filesystem

import (
	"context"
	"errors"
	"path/filepath"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Codex looks at the names of Codex files.
type Codex struct {
	// resolve is filepath.EvalSymlinks where it is nil.
	resolve func(string) (string, error)
}

var _ client.CodexFiles = Codex{}

// Missing counts only the two errors that say there is no such file.
func (c Codex) Missing(ctx context.Context, path string) bool {
	_, err := c.look(ctx, path)
	return errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR)
}

// Canonical answers nothing for a path that does not resolve.
func (c Codex) Canonical(ctx context.Context, path string) string {
	canonical, err := c.look(ctx, path)
	if err != nil {
		return ""
	}
	return canonical
}

// look resolves path beside its caller: nothing ends a call to a volume that hangs.
func (c Codex) look(ctx context.Context, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", syscall.EINVAL
	}
	resolve := c.resolve
	if resolve == nil {
		resolve = filepath.EvalSymlinks
	}
	type found struct {
		path string
		err  error
	}
	over := make(chan found, 1)
	go func() {
		canonical, err := resolve(path)
		over <- found{canonical, err}
	}()
	select {
	case seen := <-over:
		return seen.path, seen.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
