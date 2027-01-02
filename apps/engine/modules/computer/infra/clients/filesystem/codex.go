package filesystem

import (
	"context"
	"path/filepath"
	"syscall"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Codex looks at the names of Codex files.
type Codex struct {
	// resolve is filepath.EvalSymlinks where it is nil.
	resolve func(string) (string, error)
}

var _ clientport.CodexFiles = Codex{}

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
