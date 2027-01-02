//go:build unix

package tunnel

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureRootsKeepsTheDirectoriesPrivate(t *testing.T) {
	root := filepath.Join(t.TempDir(), "connector")
	must(t, ensureRoots(root))
	must(t, os.Chmod(stateRoot(root), 0o755))
	must(t, ensureRoots(root))
	for _, directory := range []string{root, profileRoot(root), stateRoot(root), runtimeRoot(root)} {
		info, err := os.Stat(directory)
		must(t, err)
		if info.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v", directory, info.Mode())
		}
	}
	must(t, os.Remove(profileRoot(root)))
	must(t, os.Symlink(t.TempDir(), profileRoot(root)))
	if err := ensureRoots(root); !errors.Is(err, errUnsafe) {
		t.Fatal(err)
	}
}

func TestRemoveRuntimeFileRemovesOnlyAPlainOwnFile(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "file")
	must(t, removeRuntimeFile(file))
	must(t, os.WriteFile(file, []byte("x"), 0o600))
	must(t, removeRuntimeFile(file))
	if _, err := os.Lstat(file); err == nil {
		t.Fatal("not removed")
	}
	target := filepath.Join(directory, "target")
	must(t, os.WriteFile(target, []byte("x"), 0o600))
	for name, plant := range map[string]func() error{
		"symlink":   func() error { return os.Symlink(target, file) },
		"hard link": func() error { return os.Link(target, file) },
		"directory": func() error { return os.Mkdir(file, 0o700) },
	} {
		must(t, plant())
		if err := removeRuntimeFile(file); !errors.Is(err, errUnsafe) {
			t.Errorf("%s: %v", name, err)
		}
		must(t, os.Remove(file))
	}
}

func TestTryLockTakesOnlyAFreePlainOwnFile(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "client.lock")
	held, err := tryLock(file)
	must(t, err)
	defer held.Close()
	if second, err := tryLock(file); second != nil || err != nil {
		t.Fatalf("a held lock: %v %v", second, err)
	}
	planted := filepath.Join(directory, "planted")
	must(t, os.Symlink(file, planted))
	if lock, err := tryLock(planted); lock != nil || !errors.Is(err, errUnsafe) {
		t.Fatalf("a link: %v %v", lock, err)
	}
}

func TestReadHealthURLMatchesTypeScript(t *testing.T) {
	var rows []struct {
		Content string
		Code    string
		Base    *string
	}
	golden(t, "tunnel-endpoint.json", &rows)
	if len(rows) == 0 {
		t.Fatal("no rows")
	}
	file := filepath.Join(t.TempDir(), "health.url")
	for _, row := range rows {
		must(t, os.WriteFile(file, []byte(row.Content), 0o600))
		base, err := readHealthURL(file)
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
	if base, err := readHealthURL(file); base != "" || err != nil {
		t.Fatalf("absent: %q %v", base, err)
	}
	target := filepath.Join(directory, "target")
	must(t, os.WriteFile(target, []byte("http://127.0.0.1:43123"), 0o600))
	for name, plant := range map[string]func() error{
		"symlink":   func() error { return os.Symlink(target, file) },
		"hard link": func() error { return os.Link(target, file) },
		"directory": func() error { return os.Mkdir(file, 0o700) },
	} {
		must(t, plant())
		if base, err := readHealthURL(file); base != "" || !errors.Is(err, errUnsafe) {
			t.Errorf("%s: %q %v", name, base, err)
		}
		must(t, os.Remove(file))
	}
	must(t, os.WriteFile(file, []byte("http://127.0.0.1:43123"), 0o644))
	must(t, os.Chmod(file, 0o644))
	base, err := readHealthURL(file)
	must(t, err)
	info, err := os.Stat(file)
	must(t, err)
	if base != "http://127.0.0.1:43123" || info.Mode().Perm() != 0o600 {
		t.Fatalf("%q %v", base, info.Mode())
	}
}
