package filesystem

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// ImageRoot is the root of the running image. The kernel executable, never a
// transport field or Shell setting, identifies it.
func ImageRoot() (workspace.Root, error) {
	executable, err := os.Executable()
	if err != nil {
		return workspace.Root{}, err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return workspace.Root{}, err
	}
	image := imageDirectory(executable)
	info, err := os.Stat(image)
	if err != nil {
		return workspace.Root{}, err
	}
	identity, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || image == string(filepath.Separator) {
		return workspace.Root{}, authority.Fail("WORKSPACE_PATH_REFUSED", "native-image")
	}
	return ProtectedRoot(image, uint64(identity.Dev), uint64(identity.Ino)), nil
}

// imageDirectory is the whole application bundle of a packaged backend.
// Standalone backends protect their executable directory.
func imageDirectory(executable string) string {
	image := filepath.Dir(executable)
	if filepath.Base(executable) == "farol-backend" && filepath.Base(image) == "app" && filepath.Base(filepath.Dir(image)) == "Resources" && filepath.Base(filepath.Dir(filepath.Dir(image))) == "Contents" {
		return filepath.Dir(filepath.Dir(filepath.Dir(image)))
	}
	return image
}

// ProtectedRoot is denial-only metadata of a root its qualified owner
// identified. It grants no access and replaces no lifetime check of the owner.
func ProtectedRoot(path string, device, inode uint64) workspace.Root {
	return workspace.Root{
		Path:   path,
		Device: strconv.FormatUint(device, 10),
		Inode:  strconv.FormatUint(inode, 10),
	}
}
