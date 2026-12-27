//go:build darwin || linux

package startup_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/preservation"
	updaternative "github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
	"github.com/legrch/farol/tests/support/role"
)

// preservedProfile makes a disposable profile and application below root. The
// Computer drain has not run there: no mutation directory stands. The app bytes
// are synthetic, and no installed application is opened or started.
func preservedProfile(t *testing.T, root string) (state string) {
	t.Helper()
	profile := filepath.Join(root, "io.github.legrch.farol")
	state = filepath.Join(profile, "farol-state")
	app := filepath.Join(root, "Farol.app")
	for _, path := range []string{profile, state, filepath.Join(root, "saved"), app, filepath.Join(app, "Contents")} {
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
	return state
}

// preserve saves the profile of preservedProfile under the real drain. Only the
// proof of the closed desktop is synthetic.
func preserve(t *testing.T, root string, drain updaternative.ComputerDrain) (pair *preservation.Pair, mutation string) {
	t.Helper()
	lock, err := drain.MutationDirectory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	open := func(path string) *os.File {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = file.Close() })
		return file
	}
	profile := filepath.Join(root, "io.github.legrch.farol")
	var info unix.Stat_t
	if err := unix.Lstat(filepath.Join(profile, "farol-state"), &info); err != nil {
		t.Fatal(err)
	}
	proof := updater.Closure{
		Desktop: release.HelperSelfIdentity{PID: int64(os.Getpid()) + 10, ProcessStart: "fixture"},
		Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "2026-12-27T03:00:00.000Z",
			LastQuitSHA256: strings.Repeat("c", 64), StateIdentity: release.HelperIdentity{
				Device: strconv.FormatUint(uint64(info.Dev), 10), Inode: strconv.FormatUint(info.Ino, 10)}},
		Drained: true, MarkerAbsent: true, ProcessGone: true,
	}
	pair, err = preservation.Capture(t.Context(), preservation.Request{
		Parent: open(filepath.Join(root, "saved")), Applications: open(root), Application: open(filepath.Join(root, "Farol.app")), Profile: open(profile), Mutation: lock, Proof: proof,
		Source:  release.Build{Version: "1.2.3", BuildID: strings.Repeat("a", 64), Digest: "76e6d78e06754c6b43fc8a68ebdb17b9a953713528122e0cd67cb150c4e5da13"},
		Observe: func(ctx context.Context) (updater.Closure, error) { return proof, drain.Check(ctx) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pair.Verify(t.Context()); err != nil {
		t.Fatal(err)
	}
	return pair, lock.Name()
}

// Use real Computer exclusions with a disposable profile.
func TestReleaseDrainPreservesAReusableProfile(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := preservedProfile(t, root)
	check := func() error { return nil }
	drain, err := container.ReleaseDrain(t.Context(), state, check)
	if err != nil {
		t.Fatal(err)
	}
	pair, mutation := preserve(t, root, drain)
	if err := drain.Close(); err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(state, mutation)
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

// A command that dies after the preservation leaves its drain standing. The next
// closed update is refused and changes nothing. Only an ordinary start of Farol
// reclaims it: there is no second way. The saved pair stays throughout.
func TestReleaseDrainOfAKilledCommandWaitsForAnOrdinaryStart(t *testing.T) {
	const flag = "FAROL_KILLED_PRESERVATION"
	if root := os.Getenv(flag); root != "" {
		drain, err := container.ReleaseDrain(t.Context(), filepath.Join(root, "io.github.legrch.farol", "farol-state"), func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		preserve(t, root, drain)
		_ = unix.Kill(os.Getpid(), unix.SIGKILL)
		select {}
	}
	root := role.Directory(t)
	state := preservedProfile(t, root)
	marker := filepath.Join(state, "secure-mcp-connector", "computer-authority", "execution-fence-mutation.lock")
	if _, err := os.Lstat(marker); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the drain stood before the command", err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestReleaseDrainOfAKilledCommandWaitsForAnOrdinaryStart$")
	cmd.Env = append(os.Environ(), flag+"="+root)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != -1 {
		t.Fatal("not killed", err, string(out))
	}
	pairs, err := os.ReadDir(filepath.Join(root, "saved"))
	if err != nil || len(pairs) != 1 {
		t.Fatal("no saved pair", pairs, err)
	}
	saved := func() {
		t.Helper()
		for _, name := range []string{"preservation.json", "Farol.app", "profile/farol-state"} {
			if _, err := os.Lstat(filepath.Join(root, "saved", pairs[0].Name(), name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	saved()
	next := func() (updaternative.ComputerDrain, error) {
		return container.ReleaseDrain(t.Context(), state, func() error { return nil })
	}
	before, err := os.Lstat(marker)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if drain, err := next(); drain != nil || err == nil || failure.Marked(err) {
			t.Fatal("the next command was not refused", err)
		}
	}
	if after, err := os.Lstat(marker); err != nil || !os.SameFile(before, after) {
		t.Fatal("a refused command took the drain away", err)
	}
	launch := role.First(t)
	launch.StateDirectory, launch.StartupMode = state, "fresh"
	if err := role.Start(t, launch, "after-a-killed-command").Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(marker); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("an ordinary start left the drain", err)
	}
	drain, err := next()
	if err != nil {
		t.Fatal(err)
	}
	if err := drain.Close(); err != nil {
		t.Fatal(err)
	}
	saved()
}
