//go:build unix

package executable

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/tests/support/tunnelfixture"
)

// The cases use disposable files only; nothing is executed.
func TestVerifyAdmitsOnlyTheSelectedCanonicalFile(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	tunnelfixture.Must(t, err)
	file := filepath.Join(directory, "tunnel-client")
	tunnelfixture.Must(t, os.WriteFile(file, []byte("#!/bin/sh\n"), 0o755))
	selected := tunnel.Executable{
		Path:   file,
		SHA256: tunnelfixture.Digest(t, file),
	}
	tunnelfixture.Must(t, Verify(selected))

	refuse := func(name string, selected tunnel.Executable, want error) {
		t.Helper()
		if err := Verify(selected); !errors.Is(err, want) || failure.Of(err) != failure.Refused {
			t.Errorf("%s: %v", name, err)
		}
	}
	with := func(path, digest string) tunnel.Executable {
		return tunnel.Executable{
			Path:   path,
			SHA256: digest,
		}
	}
	refuse("short digest", with(file, "a"), ErrSelectionInvalid)
	refuse("upper digest", with(file, strings.ToUpper(selected.SHA256)), ErrSelectionInvalid)
	refuse("relative path", with("tunnel-client", selected.SHA256), ErrSelectionInvalid)
	refuse("nul path", with(file+"\x00", selected.SHA256), ErrSelectionInvalid)
	refuse("other digest", with(file, strings.Repeat("0", 64)), ErrSelectionStale)
	refuse("other spelling", with(directory+"//tunnel-client", selected.SHA256), ErrSelectionStale)
	alias := filepath.Join(directory, "alias")
	tunnelfixture.Must(t, os.Symlink(file, alias))
	refuse("alias", with(alias, selected.SHA256), ErrSelectionStale)
	refuse("absent", with(filepath.Join(directory, "absent"), selected.SHA256), errExecutableUnsafe)
	refuse("directory", with(directory, selected.SHA256), errExecutableUnsafe)
	dangling := filepath.Join(directory, "dangling")
	tunnelfixture.Must(t, os.Symlink(filepath.Join(directory, "absent"), dangling))
	refuse("dangling alias", with(dangling, selected.SHA256), errExecutableUnsafe)
	pipe := filepath.Join(directory, "pipe")
	tunnelfixture.Must(t, syscall.Mkfifo(pipe, 0o700))
	refuse("pipe", with(pipe, selected.SHA256), errExecutableUnsafe)
	for name, mode := range map[string]os.FileMode{
		"not executable": 0o600,
		"group writable": 0o775,
		"world writable": 0o757,
	} {
		tunnelfixture.Must(t, os.Chmod(file, mode))
		refuse(name, selected, errExecutableUnsafe)
	}
	tunnelfixture.Must(t, os.Chmod(file, 0o755))
	tunnelfixture.Must(t, os.Truncate(file, 0))
	refuse("empty", selected, errExecutableUnsafe)
	// Sparse: nothing is read, the size alone refuses it.
	tunnelfixture.Must(t, os.Truncate(file, maximumExecutableBytes+1))
	refuse("oversized", selected, errExecutableUnsafe)
}

func TestSameFileComparesEveryIdentityField(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "file")
	tunnelfixture.Must(t, os.WriteFile(file, []byte("x"), 0o700))
	before := statOf(t, file)
	if !SameFile(before, before) || !safeExecutable(before) {
		t.Fatal("a file differs from itself")
	}
	tunnelfixture.Must(t, os.Chmod(file, 0o500))
	if SameFile(before, statOf(t, file)) {
		t.Fatal("a changed mode passed")
	}
	if permittedOwner(uint32(os.Geteuid()) + 1) {
		t.Fatal("a foreign owner passed")
	}
	if !permittedOwner(0) || !permittedOwner(uint32(os.Geteuid())) {
		t.Fatal("root or self refused")
	}
}

func statOf(t *testing.T, path string) unix.Stat_t {
	t.Helper()
	var info unix.Stat_t
	tunnelfixture.Must(t, unix.Lstat(path, &info))
	return info
}
