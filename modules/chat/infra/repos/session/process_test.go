//go:build darwin || linux

package session

import (
	"math"
	"os"
	"os/exec"
	"testing"
)

func TestOnlyAProcessThatDoesNotExistIsDead(t *testing.T) {
	ended := exec.Command("true")
	check(t, ended.Run())
	if alive(int64(ended.Process.Pid)) {
		t.Error("an ended and collected process is alive")
	}
	// Process 1 cannot be signalled by an ordinary user, and a number the
	// kernel cannot take names nothing that could be asked.
	for _, id := range []int64{int64(os.Getpid()), 1, math.MaxInt32 + 1, 1 << 52} {
		if !alive(id) {
			t.Errorf("%d is dead", id)
		}
	}
}
