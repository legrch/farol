//go:build darwin || linux

package input

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/profile"
)

// ReadInstallation reads the request file once, from one descriptor, and returns
// its bytes only if they are the ones that the caller's digest names. The file is
// the user's own and nobody else's.
func ReadInstallation(path, digest string) ([]byte, error) {
	unsafe, changed := delivery.Refuse(delivery.InputUnsafe), delivery.Refuse(delivery.InputChanged)
	if !profile.ValidPath(path) {
		return nil, delivery.Refuse(delivery.ArgumentsInvalid)
	}
	if real, err := filepath.EvalSymlinks(path); err != nil || real != path {
		return nil, unsafe
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, unsafe
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	first, err := descriptor.Stat(fd)
	if err != nil || first.Mode&unix.S_IFMT != unix.S_IFREG || first.Nlink != 1 || int(first.Uid) != os.Geteuid() || first.Mode&0077 != 0 ||
		first.Size < 1 || first.Size > updater.InstallationLimit {
		return nil, unsafe
	}
	data, err := io.ReadAll(io.LimitReader(file, first.Size+1))
	if err != nil {
		return nil, unsafe
	}
	var named unix.Stat_t
	last, err := descriptor.Stat(fd)
	sum := sha256.Sum256(data)
	if err != nil || int64(len(data)) != first.Size || !descriptor.Stable(first, last) || unix.Lstat(path, &named) != nil || !descriptor.Stable(first, named) ||
		hex.EncodeToString(sum[:]) != digest {
		return nil, changed
	}
	return data, nil
}
