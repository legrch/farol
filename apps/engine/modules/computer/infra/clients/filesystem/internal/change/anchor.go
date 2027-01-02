package change

import (
	"strconv"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
)

type directoryPin struct {
	parent  int
	fd      int
	name    string
	version fileVersion
}
type mutationWalk struct {
	fs        mutationFS
	pins      []directoryPin
	protected []fileVersion
}

func (w *mutationWalk) close() {
	for i := len(w.pins) - 1; i >= 0; i-- {
		w.fs.close(w.pins[i].fd)
	}
}
func (w *mutationWalk) add(parent int, name string) (int, error) {
	fd, err := w.fs.open(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		// ENOTDIR can name a refused symlink on macOS, not an absent directory.
		if v, lookupErr := w.fs.lstat(parent, name); lookupErr == nil && v.mode&unix.S_IFMT == unix.S_IFLNK {
			return -1, walk.Refusal("WORKSPACE_PATH_REFUSED")
		}
		return -1, walk.OpenError(err)
	}
	v, err := w.fs.stat(fd)
	if err != nil || v.mode&unix.S_IFMT != unix.S_IFDIR {
		w.fs.close(fd)
		return -1, walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	// Kernel directory identities cover physical path aliases too. These pins
	// come only from trusted composition, independently of Commands and grants.
	for _, protected := range w.protected {
		if v.inode(protected) {
			w.fs.close(fd)
			return -1, walk.Refusal("WORKSPACE_PATH_REFUSED")
		}
	}
	w.pins = append(w.pins, directoryPin{
		parent:  parent,
		fd:      fd,
		name:    name,
		version: v,
	})
	return fd, nil
}
func (w *mutationWalk) check() error {
	for _, p := range w.pins {
		v, err := w.fs.stat(p.fd)
		if err != nil || !v.inode(p.version) || v.mode != p.version.mode || v.uid != p.version.uid {
			return walk.Refusal("WORKSPACE_ROOT_CHANGED")
		}
		if p.name != "" {
			v, err = w.fs.lstat(p.parent, p.name)
			if err != nil || !v.inode(p.version) || v.mode&unix.S_IFMT != unix.S_IFDIR {
				return walk.Refusal("WORKSPACE_ROOT_CHANGED")
			}
		}
	}
	return nil
}
func (m *Mutable) root(d clientport.MutationDescriptor) (*mutationWalk, int, error) {
	parts, err := walk.Components(d.Root, true, false)
	if err != nil {
		return nil, -1, err
	}
	approved, err := walk.Components(d.ApprovedRoot.Path, true, false)
	if err != nil || len(approved) > len(parts) {
		return nil, -1, walk.Refusal("WORKSPACE_INVALID_REQUEST")
	}
	for i, p := range approved {
		if p != parts[i] {
			return nil, -1, walk.Refusal("WORKSPACE_INVALID_REQUEST")
		}
	}
	parse := func(s string) (uint64, error) {
		if len(s) == 0 || len(s) > 20 {
			return 0, errIdentity
		}
		for _, r := range s {
			if r < '0' || r > '9' {
				return 0, errIdentity
			}
		}
		return strconv.ParseUint(s, 10, 64)
	}
	// The saved pair stays a well-formed diagnostic observation only (see
	// walk.OpenedRoot); the pinned live directory versions keep one operation on
	// one physical root.
	_, e1 := parse(d.ApprovedRoot.Device)
	_, e2 := parse(d.ApprovedRoot.Inode)
	if e1 != nil || e2 != nil {
		return nil, -1, walk.Refusal("WORKSPACE_INVALID_REQUEST")
	}
	fd, err := m.fs.root()
	if err != nil {
		return nil, -1, walk.OpenError(err)
	}
	version, err := m.fs.stat(fd)
	if err != nil {
		m.fs.close(fd)
		return nil, -1, walk.Refusal("WORKSPACE_ROOT_CHANGED")
	}
	chain := &mutationWalk{
		fs:        m.fs,
		protected: m.protected,
		pins: []directoryPin{{
			fd:      fd,
			parent:  -1,
			version: version,
		}},
	}
	for _, part := range parts {
		fd, err = chain.add(fd, part)
		if err != nil {
			chain.close()
			return nil, -1, err
		}
	}
	v := chain.pins[len(chain.pins)-1].version
	// Same root rule as walk.OpenedRoot (owner decision D49): the root must belong to
	// the current user; group/other write on it is allowed. Stage directories
	// keep their own private-mode (0700) checks elsewhere.
	if v.uid != m.fs.uid() {
		chain.close()
		return nil, -1, walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	return chain, fd, nil
}
