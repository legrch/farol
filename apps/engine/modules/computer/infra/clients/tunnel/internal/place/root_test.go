//go:build unix

package place

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/tests/support/tunnelfixture"
)

func TestEnsureRootsKeepsTheDirectoriesPrivate(t *testing.T) {
	root := filepath.Join(t.TempDir(), "connector")
	tunnelfixture.Must(t, EnsureRoots(root))
	tunnelfixture.Must(t, os.Chmod(StateRoot(root), 0o755))
	tunnelfixture.Must(t, EnsureRoots(root))
	for _, directory := range []string{root, ProfileRoot(root), StateRoot(root), runtimeRoot(root)} {
		info, err := os.Stat(directory)
		tunnelfixture.Must(t, err)
		if info.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v", directory, info.Mode())
		}
	}
	tunnelfixture.Must(t, os.Remove(ProfileRoot(root)))
	tunnelfixture.Must(t, os.Symlink(t.TempDir(), ProfileRoot(root)))
	if err := EnsureRoots(root); !errors.Is(err, errUnsafe) {
		t.Fatal(err)
	}
}

func TestRemoveRuntimeFileRemovesOnlyAPlainOwnFile(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "file")
	tunnelfixture.Must(t, RemoveRuntimeFile(file))
	tunnelfixture.Must(t, os.WriteFile(file, []byte("x"), 0o600))
	tunnelfixture.Must(t, RemoveRuntimeFile(file))
	if _, err := os.Lstat(file); err == nil {
		t.Fatal("not removed")
	}
	target := filepath.Join(directory, "target")
	tunnelfixture.Must(t, os.WriteFile(target, []byte("x"), 0o600))
	for name, plant := range map[string]func() error{
		"symlink":   func() error { return os.Symlink(target, file) },
		"hard link": func() error { return os.Link(target, file) },
		"directory": func() error { return os.Mkdir(file, 0o700) },
	} {
		tunnelfixture.Must(t, plant())
		if err := RemoveRuntimeFile(file); !errors.Is(err, errUnsafe) {
			t.Errorf("%s: %v", name, err)
		}
		tunnelfixture.Must(t, os.Remove(file))
	}
}

func TestTryLockTakesOnlyAFreePlainOwnFile(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "client.lock")
	held, err := TryLock(file)
	tunnelfixture.Must(t, err)
	defer held.Close()
	if second, err := TryLock(file); second != nil || err != nil {
		t.Fatalf("a held lock: %v %v", second, err)
	}
	planted := filepath.Join(directory, "planted")
	tunnelfixture.Must(t, os.Symlink(file, planted))
	if lock, err := TryLock(planted); lock != nil || !errors.Is(err, errUnsafe) {
		t.Fatalf("a link: %v %v", lock, err)
	}
}

func TestReadHealthURLMatchesTypeScript(t *testing.T) {
	var rows []struct {
		Content string
		Code    string
		Base    *string
	}
	tunnelfixture.Golden(t, "tunnel-endpoint.json", &rows)
	if len(rows) == 0 {
		t.Fatal("no rows")
	}
	file := filepath.Join(t.TempDir(), "health.url")
	for _, row := range rows {
		tunnelfixture.Must(t, os.WriteFile(file, []byte(row.Content), 0o600))
		base, err := ReadHealthURL(file)
		switch {
		case row.Code != "":
			if err == nil || err.Error() != row.Code || base != "" {
				t.Errorf("%q: %q %v", row.Content, base, err)
			}
		case err != nil:
			t.Errorf("%q: %v", row.Content, err)
		case row.Base == nil && base != "" || row.Base != nil && base != *row.Base:
			t.Errorf("%q: %q", row.Content, base)
		}
	}
}

func TestReadHealthURLRefusesAFileThatCannotBeTrusted(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "health.url")
	if base, err := ReadHealthURL(file); base != "" || err != nil {
		t.Fatalf("absent: %q %v", base, err)
	}
	target := filepath.Join(directory, "target")
	tunnelfixture.Must(t, os.WriteFile(target, []byte("http://127.0.0.1:43123"), 0o600))
	for name, plant := range map[string]func() error{
		"symlink":   func() error { return os.Symlink(target, file) },
		"hard link": func() error { return os.Link(target, file) },
		"directory": func() error { return os.Mkdir(file, 0o700) },
	} {
		tunnelfixture.Must(t, plant())
		if base, err := ReadHealthURL(file); base != "" || !errors.Is(err, errUnsafe) {
			t.Errorf("%s: %q %v", name, base, err)
		}
		tunnelfixture.Must(t, os.Remove(file))
	}
	tunnelfixture.Must(t, os.WriteFile(file, []byte("http://127.0.0.1:43123"), 0o644))
	tunnelfixture.Must(t, os.Chmod(file, 0o644))
	base, err := ReadHealthURL(file)
	tunnelfixture.Must(t, err)
	info, err := os.Stat(file)
	tunnelfixture.Must(t, err)
	if base != "http://127.0.0.1:43123" || info.Mode().Perm() != 0o600 {
		t.Fatalf("%q %v", base, info.Mode())
	}
}
