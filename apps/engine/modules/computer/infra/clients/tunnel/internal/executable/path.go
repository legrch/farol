//go:build unix

package executable

import (
	"path/filepath"
	"strings"
)

// SafePath is the PATH of the system's own programs, for what the client runs.
const SafePath = "/usr/bin:/bin:/usr/sbin:/sbin"

// Absolute says that path is absolute and holds no NUL.
func Absolute(path string) bool {
	return filepath.IsAbs(path) && !strings.ContainsRune(path, 0)
}
