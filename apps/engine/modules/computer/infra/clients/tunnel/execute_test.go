//go:build unix

package tunnel

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"time"
)

func TestRunCommandBoundsTimeAndOutput(t *testing.T) {
	h := newHarness(t, "ready")
	run := func(mode string, timeout time.Duration) (bool, error) {
		h.write("command", mode)
		return runCommand(context.Background(), h.supervisor.command(h.start.Executable.Path, []string{"doctor"}, timeout))
	}
	for _, mode := range []string{"", "linger"} {
		if launched, err := run(mode, time.Minute); !launched || err != nil {
			t.Fatalf("%q: %v %v", mode, launched, err)
		}
	}
	if launched, err := run("loud", time.Minute); !launched || !errors.Is(err, errOutput) {
		t.Fatalf("loud: %v %v", launched, err)
	}
	for _, mode := range []string{"fail", "hang", "deaf"} {
		if launched, err := run(mode, 500*time.Millisecond); !launched || err == nil {
			t.Fatalf("%s: %v %v", mode, launched, err)
		}
		pid, _ := h.pid("client.pid")
		if !eventually(func() bool { return gone(pid) }) {
			t.Fatalf("%s: %d remains", mode, pid)
		}
	}
	launched, err := runCommand(context.Background(), command{
		path:      filepath.Join(h.root, "absent"),
		directory: h.root,
		timeout:   time.Minute,
	})
	if launched || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("absent: %v %v", launched, err)
	}
}
