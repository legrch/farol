package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"golang.org/x/sys/unix"
)

func TestPublishStopsBeforeRename(t *testing.T) {
	r := fixture(t)
	old := launch()
	must(t, r.Publish(t.Context(), old))
	path := filepath.Join(r.directory, "launch.json")
	original, err := os.ReadFile(path)
	must(t, err)
	next := old
	next.Generation++
	r.sync = func(fd int) error {
		expect(t, r, &old)
		return unix.EIO
	}
	refused(t, r.Publish(t.Context(), next))
	current, err := os.ReadFile(path)
	must(t, err)
	if string(current) != string(original) {
		t.Fatal("failed write changed the previous bytes")
	}
	entries, err := os.ReadDir(r.directory)
	must(t, err)
	if len(entries) != 2 {
		t.Fatal(entries)
	}
}

func TestPublishUnknownAfterRename(t *testing.T) {
	r := fixture(t)
	r.sync = func(fd int) error {
		var info unix.Stat_t
		if err := unix.Fstat(fd, &info); err != nil {
			return err
		}
		if uint32(info.Mode)&unix.S_IFMT == unix.S_IFDIR {
			return unix.EIO
		}
		return unix.Fsync(fd)
	}
	err := r.Publish(t.Context(), launch())
	if err == nil || failure.Of(err) != failure.Unknown || strings.Contains(err.Error(), "/") {
		t.Fatalf("expected unknown publication, got %v", err)
	}
	expect(t, r, new(launch()))
}

func TestPublishRefusesInvalidLaunch(t *testing.T) {
	r := fixture(t)
	value := launch()
	value.Generation = 0
	refused(t, r.Publish(t.Context(), value))
	expect(t, r, nil)
}
