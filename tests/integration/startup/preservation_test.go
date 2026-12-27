//go:build darwin || linux

package startup_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/boot/container"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/preservation"
)

// Use real Computer exclusions with a disposable profile. The launch proof
// and app bytes are synthetic. No installed application is opened or started.
func TestReleaseDrainPreservesAReusableProfile(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "io.github.legrch.farol")
	state := filepath.Join(profile, "farol-state")
	parent := filepath.Join(root, "saved")
	app := filepath.Join(root, "Farol.app")
	for _, path := range []string{profile, state, parent, app, filepath.Join(app, "Contents")} {
		mode := os.FileMode(0700)
		if path == app || filepath.Dir(path) == app {
			mode = 0755
		}
		if err := os.Mkdir(path, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "run"), []byte("run"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(app, "Contents", "run"), 0755); err != nil {
		t.Fatal(err)
	}
	makeDrainFixture(t, state)
	check := func() error { return nil }
	drain, err := container.ReleaseDrain(t.Context(), state, check)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if drain != nil {
			_ = drain.Close()
		}
	}()
	mutation, err := drain.MutationDirectory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer mutation.Close()
	open := func(path string) *os.File {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = file.Close() })
		return file
	}
	var info unix.Stat_t
	if err := unix.Lstat(state, &info); err != nil {
		t.Fatal(err)
	}
	proof := updater.Closure{
		Desktop: release.HelperSelfIdentity{PID: int64(os.Getpid()) + 10, ProcessStart: "fixture"},
		Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "2026-12-27T03:00:00.000Z",
			LastQuitSHA256: strings.Repeat("c", 64), StateIdentity: release.HelperIdentity{
				Device: strconv.FormatUint(uint64(info.Dev), 10), Inode: strconv.FormatUint(info.Ino, 10)}},
		Drained: true, MarkerAbsent: true, ProcessGone: true,
	}
	pair, err := preservation.Capture(t.Context(), preservation.Request{
		Parent: open(parent), Applications: open(filepath.Dir(app)), Application: open(app), Profile: open(profile), Mutation: mutation, Proof: proof,
		Source:  release.Build{Version: "1.2.3", BuildID: strings.Repeat("a", 64), Digest: "76e6d78e06754c6b43fc8a68ebdb17b9a953713528122e0cd67cb150c4e5da13"},
		Observe: func(ctx context.Context) (updater.Closure, error) { return proof, drain.Check(ctx) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pair.Verify(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := drain.Close(); err != nil {
		t.Fatal(err)
	}
	drain = nil
	relative, err := filepath.Rel(state, mutation.Name())
	if err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(pair.Root(), "profile", "farol-state")
	if _, err := os.Lstat(filepath.Join(saved, relative)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("backed up the live mutation", err)
	}
	// Simulate restoring the saved bytes to a separate disposable location.
	// This proves new exclusions can be acquired, never reuse the old proof.
	restored := filepath.Join(root, "restored")
	// Consume only the test-owned saved tree without normalizing its modes.
	if err := os.Rename(saved, restored); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{state, restored} {
		next, err := container.ReleaseDrain(t.Context(), path, check)
		if err != nil {
			t.Fatal(err)
		}
		if err := next.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
