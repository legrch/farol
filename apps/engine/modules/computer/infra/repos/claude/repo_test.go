package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
)

func fixture(t *testing.T) *Repo {
	t.Helper()
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r, err := New(state)
	if err != nil {
		t.Fatal(err)
	}
	if r.directory != filepath.Join(state, "secure-mcp-claude") {
		t.Fatal(r.directory)
	}
	return r
}

func launch() claude.Launch {
	return claude.Launch{
		File:       "/run/computer-go-launch.json",
		SHA256:     strings.Repeat("ab", 32),
		RuntimeID:  "runtime-1",
		Generation: 7,
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func expect(t *testing.T, r *Repo, want *claude.Launch) {
	t.Helper()
	got, err := r.ReadLaunch(t.Context())
	must(t, err)
	if (got == nil) != (want == nil) || got != nil && *got != *want {
		t.Fatalf("read %+v, want %+v", got, want)
	}
}

func refused(t *testing.T, err error) {
	t.Helper()
	if err == nil || failure.Of(err) != failure.Refused || strings.Contains(err.Error(), "/") {
		t.Fatalf("expected a refusal without a path, got %v", err)
	}
}

func TestFreshState(t *testing.T) {
	r := fixture(t)
	expect(t, r, nil)
	must(t, r.WithdrawLaunch(t.Context(), launch()))
	entries, err := os.ReadDir(filepath.Dir(r.directory))
	must(t, err)
	if len(entries) != 0 {
		t.Fatal(entries)
	}
}

func TestPrivateDirectoryAndLock(t *testing.T) {
	r := fixture(t)
	must(t, r.PublishLaunch(t.Context(), launch()))
	for name, mode := range map[string]os.FileMode{
		"":            0o700,
		"launch.json": 0o600,
		"launch.lock": 0o600,
	} {
		path := filepath.Join(r.directory, name)
		info, err := os.Lstat(path)
		must(t, err)
		if info.Mode().Perm() != mode {
			t.Errorf("%s has mode %v", name, info.Mode())
		}
	}
	lock := filepath.Join(r.directory, "launch.lock")
	must(t, os.Chmod(lock, 0o640))
	refused(t, r.WithdrawLaunch(t.Context(), launch()))
	expect(t, r, new(launch()))
	must(t, os.Chmod(r.directory, 0o750))
	_, err := r.ReadLaunch(t.Context())
	refused(t, err)
	refused(t, r.PublishLaunch(t.Context(), launch()))
}

func TestDirectoryLink(t *testing.T) {
	r := fixture(t)
	other := fixture(t)
	must(t, other.PublishLaunch(t.Context(), launch()))
	must(t, os.Symlink(other.directory, r.directory))
	_, err := r.ReadLaunch(t.Context())
	refused(t, err)
	refused(t, r.WithdrawLaunch(t.Context(), launch()))
	refused(t, r.PublishLaunch(t.Context(), launch()))
	expect(t, other, new(launch()))
}
