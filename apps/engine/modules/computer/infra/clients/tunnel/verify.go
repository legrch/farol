//go:build unix

package tunnel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// The check of the selected executable: its digest is read through the opened
// file, and file and name must be the same before and after. The check does not
// hold the file: what runs later is whatever the path names then.

const maximumExecutableBytes = 128 * 1024 * 1024

var (
	errSelectionInvalid = failure.New(failure.Refused, "TUNNEL_CLIENT_SELECTION_INVALID")
	errExecutableUnsafe = failure.New(failure.Refused, "TUNNEL_CLIENT_EXECUTABLE_UNSAFE")
	errSelectionStale   = failure.New(failure.Refused, "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE")
)

// Verify confirms that the path is the canonical selected file with the
// selected digest. It runs nothing.
func (s *Supervisor) Verify(_ context.Context, selected tunnel.Executable) error {
	return verifyExecutable(selected)
}

// Programs names the tunnel clients that a host is given.
type Programs struct{}

var _ client.TunnelPrograms = Programs{}

// Named is the canonical path and the digest of the file at an absolute path.
func (Programs) Named(path string) (*tunnel.Executable, error) {
	if !absolute(path) {
		return nil, errSelectionInvalid
	}
	canonical, fingerprint, err := pin(path)
	if err != nil {
		return nil, err
	}
	return &tunnel.Executable{Path: canonical, SHA256: fingerprint}, nil
}

func verifyExecutable(selected tunnel.Executable) error {
	if !digest.Valid(selected.SHA256) || !absolute(selected.Path) {
		return errSelectionInvalid
	}
	canonical, fingerprint, err := pin(selected.Path)
	if err != nil {
		return err
	}
	if selected.Path != canonical || selected.SHA256 != fingerprint {
		return errSelectionStale
	}
	return nil
}

func permittedOwner(uid uint32) bool {
	return uid == 0 || uid == uint32(os.Geteuid())
}

func safeExecutable(info unix.Stat_t) bool {
	return info.Mode&unix.S_IFMT == unix.S_IFREG && info.Size >= 1 && info.Size <= maximumExecutableBytes &&
		permittedOwner(info.Uid) && info.Mode&0o111 != 0 && info.Mode&0o022 == 0
}

func sameFile(a, b unix.Stat_t) bool {
	return descriptor.Same(a, b) && a.Size == b.Size && a.Mode == b.Mode &&
		a.Uid == b.Uid && a.Gid == b.Gid && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// pin reads the file a path leads to and returns its canonical path and digest.
func pin(path string) (string, string, error) {
	var named, target, opened, after unix.Stat_t
	if unix.Lstat(path, &named) != nil {
		return "", "", errExecutableUnsafe
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || unix.Lstat(canonical, &target) != nil {
		return "", "", errExecutableUnsafe
	}
	kind := named.Mode & unix.S_IFMT
	if (kind != unix.S_IFREG && kind != unix.S_IFLNK) || !permittedOwner(named.Uid) || !safeExecutable(target) {
		return "", "", errExecutableUnsafe
	}
	handle, err := unix.Open(canonical, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", "", errExecutableUnsafe
	}
	file := os.NewFile(uintptr(handle), canonical)
	defer file.Close()
	if unix.Fstat(handle, &opened) != nil || !safeExecutable(opened) || !sameFile(target, opened) {
		return "", "", errExecutableUnsafe
	}
	// Only the inspected size: a growing file must not extend the read.
	hash := sha256.New()
	if _, err := io.CopyN(hash, file, opened.Size); err != nil {
		return "", "", errExecutableUnsafe
	}
	if unix.Fstat(handle, &after) != nil || !sameFile(opened, after) ||
		unix.Lstat(canonical, &after) != nil || !sameFile(opened, after) ||
		unix.Lstat(path, &after) != nil || !sameFile(named, after) {
		return "", "", errExecutableUnsafe
	}
	if again, err := filepath.EvalSymlinks(path); err != nil || again != canonical {
		return "", "", errExecutableUnsafe
	}
	return canonical, hex.EncodeToString(hash.Sum(nil)), nil
}
