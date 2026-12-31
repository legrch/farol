//go:build darwin || linux

package codex

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestSameSeesWhatWasReplaced(t *testing.T) {
	r := run(t, "")
	attached := r.attach()
	_ = r.listener.Close()
	if err := attached.Same(context.Background()); refusal(err).Code != domain.SocketNotFound {
		t.Error("no socket: ", err)
	}
	// Another file is there first, so that the inode is not given out again.
	if err := os.WriteFile(filepath.Join(r.root, "filler"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r.listen()
	if err := attached.Same(context.Background()); refusal(err).Code != domain.SocketInvalid {
		t.Error("another socket: ", err)
	}

	r = run(t, "")
	attached = r.attach()
	raw, err := os.ReadFile(r.host.Executable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.host.Executable, raw, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := attached.Same(context.Background()); refusal(err).Code != domain.RouteUnavailable {
		t.Error("another executable: ", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if attached.Same(ctx) == nil {
		t.Error("cancelled")
	}
}
