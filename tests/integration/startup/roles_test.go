//go:build unix

package startup_test

import (
	"runtime"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
)

// descriptors identifies every open descriptor by number and file.
func descriptors() map[[3]uint64]bool {
	held := map[[3]uint64]bool{}
	var st syscall.Stat_t
	for fd := 0; fd < 1024; fd++ {
		if syscall.Fstat(fd, &st) == nil {
			held[[3]uint64{uint64(fd), uint64(st.Dev), uint64(st.Ino)}] = true
		}
	}
	return held
}

// A one-shot command builds its role and nothing of serve: its root takes no
// profile, so it cannot hold a claim of serve, and building it opens no file
// and starts no work.
func TestOneShotRolesOpenAndStartNothing(t *testing.T) {
	for name, build := range map[string]func(){
		"launcher":      func() { container.ReleaseLauncher() },
		"closed helper": func() { container.ReleaseClosedHelper() },
		"live helper":   func() { container.ReleaseLiveHelper() },
		"slot":          func() { container.ReleaseSlot(boot.BuildID) },
		"install":       func() { container.ReleaseInstall() },
		"recovery":      func() { container.ChatRecovery(boot.BuildID) },
		"preservation":  func() { container.ChatPreservation(boot.BuildID) },
		"inspection":    func() { container.ChatInspection(boot.BuildID) },
	} {
		t.Run(name, func(t *testing.T) {
			before, running := descriptors(), runtime.NumGoroutine()
			build()
			for held := range descriptors() {
				if !before[held] {
					t.Error("opened descriptor", held[0])
				}
			}
			if now := runtime.NumGoroutine(); now > running {
				t.Error("started goroutines", now-running)
			}
		})
	}
}
