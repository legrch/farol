//go:build unix

package filesystem

import (
	"os"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Entry does not follow the name. A name that cannot be read holds nothing.
func (Executables) Entry(name string) codex.Entry {
	info, err := os.Lstat(name)
	if err != nil {
		return codex.Absent
	}
	if info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return codex.Named
	}
	return codex.Other
}
