package engine

import (
	"io/fs"
	"syscall"
	"time"
)

// accessed is when the file was last read.
func accessed(info fs.FileInfo) time.Time {
	at := info.Sys().(*syscall.Stat_t).Atimespec
	return time.Unix(at.Sec, at.Nsec)
}
