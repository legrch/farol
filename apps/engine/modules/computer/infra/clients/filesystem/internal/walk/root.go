package walk

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/pkg/descriptor"
)

// OpenRoot opens the approved root alone.
func OpenRoot(d clientport.Descriptor) (int, error) {
	fd, _, err := OpenedRoot(d)
	return fd, err
}

// OpenedRoot observes the approved ancestor while opening the no-follow chain.
// The binding is usable only after the caller completes its final root recheck.
func OpenedRoot(d clientport.Descriptor) (int, *clientport.DirectoryBinding, error) {
	parts, err := Components(d.Root, true, false)
	if err != nil {
		return -1, nil, err
	}
	approved, err := Components(d.ApprovedRoot.Path, true, false)
	if err != nil {
		return -1, nil, err
	}
	if len(approved) > len(parts) {
		return -1, nil, Refusal("WORKSPACE_INVALID_REQUEST")
	}
	for i, part := range approved {
		if parts[i] != part {
			return -1, nil, Refusal("WORKSPACE_INVALID_REQUEST")
		}
	}
	for _, raw := range []string{d.ApprovedRoot.Device, d.ApprovedRoot.Inode} {
		if len(raw) == 0 || len(raw) > 20 {
			return -1, nil, Refusal("WORKSPACE_INVALID_REQUEST")
		}
		for _, r := range raw {
			if r < '0' || r > '9' {
				return -1, nil, Refusal("WORKSPACE_INVALID_REQUEST")
			}
		}
	}
	// The saved pair is the approval record's diagnostic observation, not an
	// authority input: an approved workspace is the folder at its path (owner
	// decision 2026-11-22). It must stay well formed, but a reboot that
	// renumbers the volume no longer refuses. Physical continuity within one
	// operation is still enforced by the held no-follow descriptors and the
	// caller's live before/after root recheck.
	if _, err := strconv.ParseUint(d.ApprovedRoot.Device, 10, 64); err != nil || len(d.ApprovedRoot.Device) > 20 {
		return -1, nil, Refusal("WORKSPACE_INVALID_REQUEST")
	}
	if _, err := strconv.ParseUint(d.ApprovedRoot.Inode, 10, 64); err != nil || len(d.ApprovedRoot.Inode) > 20 {
		return -1, nil, Refusal("WORKSPACE_INVALID_REQUEST")
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, nil, OpenAtError(err, "root")
	}
	var ancestor unix.Stat_t
	for i, part := range parts {
		child, err := Directory(fd, part)
		unix.Close(fd)
		if err != nil {
			return -1, nil, err
		}
		fd = child
		if i == len(approved)-1 {
			// The approved ancestor must still be a real, statable directory;
			// its live identity is this operation's witness of it.
			a, err := descriptor.Stat(fd)
			if err != nil {
				unix.Close(fd)
				return -1, nil, Refusal("WORKSPACE_PATH_REFUSED")
			}
			ancestor = a
		}
	}
	s, err := descriptor.Stat(fd)
	if err != nil {
		unix.Close(fd)
		return -1, nil, Refusal("WORKSPACE_PATH_REFUSED")
	}
	// Owner decision D49 (2026-11-25): the root must belong to the current user,
	// but a root that other local users can write to (mode&0022) is allowed and
	// marked, so the UI can warn. Security boundaries live in the sandbox, as in
	// the agent tools this product sits beside; a foreign-owned root stays refused.
	if s.Uid != uint32(os.Getuid()) {
		unix.Close(fd)
		return -1, nil, PathRefusal("root", "unsafe_root")
	}
	return fd, &clientport.DirectoryBinding{
		Root: "/" + strings.Join(parts, "/"),
		ApprovedRoot: workspace.Root{
			Path:   "/" + strings.Join(approved, "/"),
			Device: d.ApprovedRoot.Device,
			Inode:  d.ApprovedRoot.Inode,
		},
		Physical: workspace.Root{
			Path:   "/" + strings.Join(parts, "/"),
			Device: strconv.FormatUint(uint64(s.Dev), 10),
			Inode:  strconv.FormatUint(s.Ino, 10),
		},
		ApprovedPhysical: workspace.Root{
			Path:   "/" + strings.Join(approved, "/"),
			Device: strconv.FormatUint(uint64(ancestor.Dev), 10),
			Inode:  strconv.FormatUint(ancestor.Ino, 10),
		},
		WritableByOthers: s.Mode&0022 != 0,
	}, nil
}

// RecheckBinding reopens the root chain and requires both the effective root
// and the approved ancestor to be the same live directories this operation
// opened, so a narrowed operation cannot pass over a replaced ancestor.
func RecheckBinding(d clientport.Descriptor, opened *clientport.DirectoryBinding) error {
	fd, after, err := OpenedRoot(d)
	if err != nil {
		return err
	}
	unix.Close(fd)
	if opened == nil || after.Physical != opened.Physical || after.ApprovedPhysical != opened.ApprovedPhysical {
		return Refusal("WORKSPACE_ROOT_CHANGED")
	}
	return nil
}

// RecheckRoot refuses a root that is no longer the one seen before.
func RecheckRoot(d clientport.Descriptor, before unix.Stat_t) error {
	fd, err := OpenRoot(d)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	after, err := descriptor.Stat(fd)
	if err != nil || !descriptor.Same(before, after) {
		return Refusal("WORKSPACE_ROOT_CHANGED")
	}
	return nil
}
