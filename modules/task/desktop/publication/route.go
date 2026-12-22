package publication

import (
	"path/filepath"
	"strings"

	"github.com/legrch/farol/modules/task/domain/task"
	"github.com/legrch/farol/transport/desktop"
)

// ValidRoute reports whether a host and private scratch may name a current read.
func ValidRoute(hostID, scratch string) bool {
	return desktop.ValidID(hostID) && task.Text(scratch, 4096) && strings.TrimSpace(scratch) == scratch && filepath.IsAbs(scratch) && scratch != string(filepath.Separator) && filepath.Clean(scratch) == scratch
}
