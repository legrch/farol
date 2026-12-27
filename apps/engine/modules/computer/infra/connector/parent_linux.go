package connector

import (
	"io/fs"
	"os"
	"syscall"
)

// connectorParent is where the engine makes every listener's private root:
// pkg/socket creates it in /tmp on Linux, whatever TMPDIR says.
const connectorParent = "/tmp"

// /tmp is writable by every user, so, as the engine requires before it listens,
// only root's sticky directory keeps another user from replacing the root
// below it.
func qualifiedParent() bool {
	info, err := os.Lstat(connectorParent)
	return err == nil && stickyRoot(info)
}

func stickyRoot(info fs.FileInfo) bool {
	if info == nil || !info.IsDir() || info.Mode()&fs.ModeSticky == 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0
}
