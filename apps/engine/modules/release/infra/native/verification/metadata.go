//go:build darwin || linux

package verification

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	claim "github.com/legrch/farol/apps/engine/modules/release/domain/verification"
)

// heldArtifact keeps the admitted external metadata open through its use.
// Calls are serialized by its owner; a failed check permanently revokes it.
type heldArtifact struct {
	path    string
	file    *os.File
	parents targetState
	initial unix.Stat_t
	data    []byte
	refused bool
}

func holdArtifact(ctx context.Context, path string, m selection.Manifest, expected string) (*heldArtifact, error) {
	if ctx == nil || ctx.Err() != nil || m.TeamID != "" || m.Channel != selection.OwnerBeta || !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Base(path) != claim.Artifact || len(path) > 4096 || strings.ContainsRune(path, 0) || len(strings.Split(path, string(filepath.Separator))) > 128 {
		return nil, errFile
	}
	h := &heldArtifact{path: path}
	if !h.parents.ancestors(filepath.Dir(path), true) {
		return nil, errFile
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	h.file = os.NewFile(uintptr(fd), path)
	if err = unix.Fstat(fd, &h.initial); err != nil || h.initial.Mode&unix.S_IFMT != unix.S_IFREG || h.initial.Mode&0022 != 0 || int(h.initial.Uid) != os.Geteuid() || h.initial.Nlink != 1 || h.initial.Size < 1 || h.initial.Size > claim.MaxDocumentBytes {
		return nil, errors.Join(errFile, err, h.file.Close())
	}
	h.data, err = io.ReadAll(io.LimitReader(h.file, h.initial.Size+1))
	core, ok := claim.Claims(h.data, m)
	if err != nil || sum(h.data) != expected || !core || !ok || h.check(ctx) != nil {
		return nil, errors.Join(errFile, err, h.file.Close())
	}
	return h, nil
}

func (h *heldArtifact) check(ctx context.Context) error {
	if h == nil || h.file == nil || h.refused {
		return errFile
	}
	fail := func() error { h.refused = true; return errFile }
	if ctx == nil || ctx.Err() != nil || !h.parents.ancestors(filepath.Dir(h.path), false) {
		return fail()
	}
	var opened, named unix.Stat_t
	if unix.Fstat(int(h.file.Fd()), &opened) != nil || unix.Lstat(h.path, &named) != nil || !untouched(h.initial, opened) || !untouched(h.initial, named) {
		return fail()
	}
	data := make([]byte, len(h.data)+1)
	n, err := h.file.ReadAt(data, 0)
	if err != nil && err != io.EOF {
		return fail()
	}
	if n != len(h.data) || !bytes.Equal(data[:n], h.data) {
		return fail()
	}
	if unix.Fstat(int(h.file.Fd()), &opened) != nil || unix.Lstat(h.path, &named) != nil || !untouched(h.initial, opened) || !untouched(h.initial, named) || !h.parents.ancestors(filepath.Dir(h.path), false) || ctx.Err() != nil {
		return fail()
	}
	return nil
}

func (h *heldArtifact) close() error {
	if h == nil || h.file == nil {
		return errFile
	}
	h.refused = true
	err := h.file.Close()
	h.file = nil
	return err
}
