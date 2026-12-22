package filesystem

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/mutation"
	"golang.org/x/sys/unix"
)

// The Linux rename calls through real descriptors: no replacement, a true
// exchange, and nothing but a single name against a pinned directory.
func TestNativeMutationRenameFlags(t *testing.T) {
	base := t.TempDir()
	open := func(path string) int {
		t.Helper()
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = unix.Close(fd) })
		return fd
	}
	from, to := filepath.Join(base, "from"), filepath.Join(base, "to")
	for _, dir := range []string{from, filepath.Join(to, "deeper")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, text := range map[string]string{filepath.Join(from, "a"): "a", filepath.Join(to, "b"): "b", filepath.Join(to, "deeper", "c"): "c"} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	requireText := func(path, want string) {
		t.Helper()
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("%s holds %q, want %q (%v)", path, got, want, err)
		}
	}
	fs, fromFD, toFD := nativeMutationFS(), open(from), open(to)

	if err := fs.moveExclusive(fromFD, "a", toFD, "b"); !errors.Is(err, unix.EEXIST) {
		t.Fatal("exclusive move replaced an existing name", err)
	}
	for _, rename := range []func(int, string, int, string) error{fs.moveExclusive, fs.swap} {
		for _, longer := range []string{"deeper/c", "deeper/new", "..", ".", ""} {
			if err := rename(fromFD, "a", toFD, longer); !errors.Is(err, unix.EINVAL) {
				t.Fatalf("renamed to %q: %v", longer, err)
			}
			if err := rename(toFD, longer, fromFD, "a"); !errors.Is(err, unix.EINVAL) {
				t.Fatalf("renamed from %q: %v", longer, err)
			}
		}
	}
	if err := fs.swap(fromFD, "a", toFD, "absent"); !errors.Is(err, unix.ENOENT) {
		t.Fatal("exchange with an absent name", err)
	}
	requireText(filepath.Join(from, "a"), "a")
	requireText(filepath.Join(to, "b"), "b")
	requireText(filepath.Join(to, "deeper", "c"), "c")

	if err := fs.swap(fromFD, "a", toFD, "b"); err != nil {
		t.Fatal(err)
	}
	requireText(filepath.Join(from, "a"), "b")
	requireText(filepath.Join(to, "b"), "a")
	if err := fs.moveExclusive(fromFD, "a", toFD, "moved"); err != nil {
		t.Fatal(err)
	}
	requireText(filepath.Join(to, "moved"), "b")
	if _, err := os.Lstat(filepath.Join(from, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("exclusive move left the source", err)
	}
}

// A kernel without renameat2 is a refusal with no effect, never an unknown
// outcome. The answer is injected: no such kernel is available to a test.
type missingRenameFS struct{ *fakeMutationFS }

func (missingRenameFS) swap(int, string, int, string) error {
	return unimplemented(unix.ENOSYS)
}

func (missingRenameFS) moveExclusive(int, string, int, string) error {
	return unimplemented(unix.ENOSYS)
}

func TestMutationMissingRenameRefusesWithoutEffect(t *testing.T) {
	hash := payloadHash([]byte("old"))
	for _, c := range []struct {
		name, code string
		op         mutation.Operation
	}{
		{"exchange", "WORKSPACE_PATH_REFUSED", mutation.Write{RelativePath: "note.md", Content: "new", ExpectedSHA256: &hash}},
		{"exclusive", "WORKSPACE_MUTATION_CONFLICT", mutation.Remove{RelativePath: "note.md", ExpectedSHA256: hash}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, f := fakeMutable()
			original := f.file("old")
			f.work.children["note.md"] = original
			m.fs = missingRenameFS{f}
			out, err := m.Mutate(context.Background(), fakeRequest(c.op))
			nativeCode(t, err, c.code)
			if out != nil || f.work.children["note.md"] != original || string(original.data) != "old" || stageOf(f) != nil {
				t.Fatal("a missing rename had an effect or left a stage")
			}
		})
	}
	if err := unimplemented(unix.EIO); !errors.Is(err, unix.EIO) {
		t.Fatal("another failure was rewritten", err)
	}
	if err := unimplemented(nil); err != nil {
		t.Fatal(err)
	}
}
