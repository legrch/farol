package engine

import (
	"io/fs"
	"syscall"
	"time"
)

// accessed is when the file was last read.
func accessed(info fs.FileInfo) time.Time {
	at := info.Sys().(*syscall.Stat_t).Atim
	return time.Unix(int64(at.Sec), int64(at.Nsec))
}
