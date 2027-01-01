package filesystem

import (
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Canonical accepts clean absolute paths below the filesystem root.
func Canonical(s string) bool {
	return task.Text(s, 4096) && filepath.IsAbs(s) && s != string(filepath.Separator) && filepath.Clean(s) == s
}
