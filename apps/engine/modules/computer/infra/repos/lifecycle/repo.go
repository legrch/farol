// Package lifecycle is the Computer MCP lifetime's files under one launch root,
// in the names, bytes, modes and lock protocol of the TypeScript owner that
// shares them: apps of both versions read each other's state.
//
// A marker is never repaired: a foreign one, or a half written one that could
// admit somebody, refuses and stays where it is.
package lifecycle

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/id"
)

// Repo holds only paths: nothing is touched until a method asks.
type Repo struct {
	root      string
	directory string
	sync      func(int) error
	close     func(int) error
}

var _ repoport.Lifecycle = (*Repo)(nil)

// Root is the launch root under a state directory that the connector, its
// processes and the context owner share. The desktop app names it the same.
func Root(stateDirectory string) string {
	return filepath.Join(stateDirectory, "secure-mcp-connector", "computer-authority")
}

// LocalRoot names the local client's markers without creating them.
func LocalRoot(stateDirectory string) string {
	return filepath.Join(stateDirectory, "secure-mcp-claude", "computer-authority")
}

// New takes the launch root.
func New(root string) (*Repo, error) {
	if !filepath.IsAbs(root) || strings.ContainsRune(root, 0) {
		return nil, domain.ErrLifecycleRoot
	}
	return &Repo{
		root:      root,
		directory: filepath.Join(root, lifecycle.Directory),
		sync:      unix.Fsync,
		close:     unix.Close,
	}, nil
}

func kind(info unix.Stat_t) uint32 {
	return uint32(info.Mode) & unix.S_IFMT
}

// canonical reports whether a path is reached through no link.
func canonical(path string) bool {
	resolved, err := filepath.EvalSymlinks(path)
	return err == nil && resolved == path
}

func (r *Repo) EnsureDirectory() error {
	if err := os.MkdirAll(r.directory, 0o700); err != nil {
		return err
	}
	for _, name := range []string{r.root, r.directory} {
		var info unix.Stat_t
		if err := unix.Lstat(name, &info); err != nil {
			return err
		}
		if kind(info) != unix.S_IFDIR || !descriptor.Owned(info) || !canonical(name) {
			return domain.ErrLifecycleUnsafe
		}
	}
	return nil
}

// in runs one step on a descriptor of the lifecycle directory. A marker is
// judged by its own type, so the step never follows one.
func (r *Repo) in(flags int, step func(dir int) error) error {
	dir, err := unix.Open(r.directory, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|flags, 0)
	if err != nil {
		return err
	}
	return errors.Join(step(dir), r.close(dir))
}

// change runs one step that writes. Once the step answers that the directory
// was changed, no later failure, its closing included, can answer that nothing
// happened.
func (r *Repo) change(flags int, step func(dir int) (bool, error)) error {
	changed := false
	err := r.in(flags, func(dir int) (err error) {
		changed, err = step(dir)
		return err
	})
	if changed {
		return lifecycle.Doubtful(err)
	}
	return err
}

// list answers the names of a directory in byte order.
func list(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	slices.Sort(names)
	return names, nil
}

func (r *Repo) ListMarkers() ([]string, error) {
	return list(r.directory)
}

func (r *Repo) ListFences() ([]string, error) {
	names, err := list(filepath.Join(r.root, fence.Directory))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return names, err
}

func (r *Repo) SyncDirectory() error {
	return lifecycle.Doubtful(r.in(unix.O_NOFOLLOW, func(dir int) error { return r.sync(dir) }))
}

// NewIdentity is a random version 4 identity, as the member markers are named.
func (r *Repo) NewIdentity() (string, error) {
	return id.Random{}.New()
}
