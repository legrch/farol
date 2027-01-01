package sparkle

import (
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestAbsentFramework(t *testing.T) {
	updater := New(filepath.Join(t.TempDir(), "Host.app", "Contents", "Resources", "app", "farol-backend"))
	if update.Possible(updater.Place()) || updater.Place().Framework || updater.Installed() != (update.Release{}) {
		t.Fatal("missing framework enabled updates")
	}
	if got := updater.Loop(func() int { return 41 }); got != 41 {
		t.Fatalf("exit %d", got)
	}
}
