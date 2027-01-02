//go:build darwin || linux

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestSameSeesWhatWasReplaced(t *testing.T) {
	r := run(t, "")
	attached := r.attach()
	_ = r.Listener.Close()
	if err := attached.Same(context.Background()); refusal(err).Code != codex.SocketNotFound {
		t.Error("no socket: ", err)
	}
	// Another file is there first, so that the inode is not given out again.
	if err := os.WriteFile(filepath.Join(r.Root, "filler"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r.Listen()
	if err := attached.Same(context.Background()); refusal(err).Code != codex.SocketInvalid {
		t.Error("another socket: ", err)
	}

	r = run(t, "")
	attached = r.attach()
	raw, err := os.ReadFile(r.Host.Executable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.Host.Executable, raw, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := attached.Same(context.Background()); refusal(err).Code != codex.RouteUnavailable {
		t.Error("another executable: ", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if attached.Same(ctx) == nil {
		t.Error("cancelled")
	}
}
