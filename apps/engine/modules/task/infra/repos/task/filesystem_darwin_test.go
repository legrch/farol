//go:build darwin

package task

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestFilesystemStableComparesIdentityAndSizeFields(t *testing.T) {
	a := unix.Stat_t{
		Dev:   1,
		Ino:   2,
		Mode:  0o600,
		Uid:   3,
		Gid:   4,
		Nlink: 1,
		Size:  10,
	}
	if !filesystemStable(a, a) {
		t.Fatal("identical stat unstable")
	}
	for name, mutate := range map[string]func(*unix.Stat_t){
		"dev":   func(s *unix.Stat_t) { s.Dev++ },
		"ino":   func(s *unix.Stat_t) { s.Ino++ },
		"mode":  func(s *unix.Stat_t) { s.Mode = 0o644 },
		"uid":   func(s *unix.Stat_t) { s.Uid++ },
		"gid":   func(s *unix.Stat_t) { s.Gid++ },
		"nlink": func(s *unix.Stat_t) { s.Nlink++ },
		"size":  func(s *unix.Stat_t) { s.Size++ },
		"mtime": func(s *unix.Stat_t) { s.Mtim.Nsec++ },
		"ctime": func(s *unix.Stat_t) { s.Ctim.Nsec++ },
	} {
		b := a
		mutate(&b)
		if filesystemStable(a, b) {
			t.Fatalf("%s change reported stable", name)
		}
	}
}
