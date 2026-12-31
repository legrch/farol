//go:build unix

package filesystem

import (
	"errors"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"golang.org/x/sys/unix"
)

// Resolve follows every link of the name and spells the file as the platform
// stores it, which is what the probe compares with.
func (Executables) Resolve(name string) (string, codex.Refusal) {
	var target unix.Stat_t
	if err := unix.Stat(name, &target); errors.Is(err, unix.ELOOP) {
		return "", codex.SymlinkLoop
	}
	resolved, err := filepath.EvalSymlinks(name)
	if err != nil || !filepath.IsAbs(resolved) {
		return "", codex.Unreadable
	}
	canonical, err := stored(resolved)
	if err != nil {
		return "", codex.Unreadable
	}
	return canonical, ""
}
