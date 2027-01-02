//go:build unix

package process

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/executable"
	"github.com/legrch/farol/tests/support/tunnelfixture"
)

func TestRunCommandBoundsTimeAndOutput(t *testing.T) {
	root := t.TempDir()
	client := filepath.Join(root, "tunnel-client")
	tunnelfixture.Must(t, os.WriteFile(client, []byte(tunnelfixture.Client), 0o700))
	remaining := func(name string) int {
		content, err := os.ReadFile(filepath.Join(root, name))
		tunnelfixture.Must(t, err)
		pid, err := strconv.Atoi(strings.TrimSpace(string(content)))
		tunnelfixture.Must(t, err)
		if tunnelfixture.Eventually(func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }) {
			return 0
		}
		return pid
	}
	run := func(mode string, timeout time.Duration) (bool, error) {
		tunnelfixture.Must(t, os.WriteFile(filepath.Join(root, "command"), []byte(mode), 0o600))
		return RunCommand(context.Background(), Command{
			Path:        client,
			Arguments:   []string{"doctor"},
			Directory:   root,
			Timeout:     timeout,
			Environment: []string{"PATH=" + root + ":" + executable.SafePath},
		})
	}
	for _, mode := range []string{"", "linger"} {
		if launched, err := run(mode, time.Minute); !launched || err != nil {
			t.Fatalf("%q: %v %v", mode, launched, err)
		}
	}
	if pid := remaining("grandchild.pid"); pid != 0 {
		t.Fatalf("linger: the descendant %d remains", pid)
	}
	if launched, err := run("loud", time.Minute); !launched || !errors.Is(err, errOutput) {
		t.Fatalf("loud: %v %v", launched, err)
	}
	for _, mode := range []string{"fail", "hang", "deaf"} {
		if launched, err := run(mode, 500*time.Millisecond); !launched || err == nil {
			t.Fatalf("%s: %v %v", mode, launched, err)
		}
		if pid := remaining("client.pid"); pid != 0 {
			t.Fatalf("%s: %d remains", mode, pid)
		}
	}
	launched, err := RunCommand(context.Background(), Command{
		Path:      filepath.Join(root, "absent"),
		Directory: root,
		Timeout:   time.Minute,
	})
	if launched || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("absent: %v %v", launched, err)
	}
}
