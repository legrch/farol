//go:build unix

package tunnel

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// What the owner names may be an alias; what is run is the file itself.
func TestNamedIsTheFileBehindThePathAndItsDigest(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	file, alias := filepath.Join(directory, "tunnel-client"), filepath.Join(directory, "alias")
	must(t, os.WriteFile(file, []byte("client"), 0o755))
	must(t, os.Symlink(file, alias))
	for _, path := range []string{file, alias} {
		named, err := Programs{}.Named(path)
		if err != nil || *named != (client.TunnelExecutable{Path: file, SHA256: digestOf(t, file)}) {
			t.Error(path, named, err)
		}
		must(t, (&Supervisor{}).Verify(context.Background(), *named))
	}
	for path, want := range map[string]error{
		"tunnel-client": errSelectionInvalid, file + "\x00": errSelectionInvalid,
		directory: errExecutableUnsafe, filepath.Join(directory, "absent"): errExecutableUnsafe,
	} {
		if named, err := (Programs{}).Named(path); named != nil || !errors.Is(err, want) || failure.Of(err) != failure.Refused {
			t.Errorf("%q: %v %v", path, named, err)
		}
	}
}

// The cases use disposable files only; nothing is executed.
func TestVerifyAdmitsOnlyTheSelectedCanonicalFile(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	file := filepath.Join(directory, "tunnel-client")
	must(t, os.WriteFile(file, []byte("#!/bin/sh\n"), 0o755))
	selected := client.TunnelExecutable{Path: file, SHA256: digestOf(t, file)}
	s := &Supervisor{}
	must(t, s.Verify(context.Background(), selected))

	refuse := func(name string, selected client.TunnelExecutable, want error) {
		t.Helper()
		if err := s.Verify(context.Background(), selected); !errors.Is(err, want) || failure.Of(err) != failure.Refused {
			t.Errorf("%s: %v", name, err)
		}
	}
	with := func(path, digest string) client.TunnelExecutable {
		return client.TunnelExecutable{Path: path, SHA256: digest}
	}
	refuse("short digest", with(file, "a"), errSelectionInvalid)
	refuse("upper digest", with(file, strings.ToUpper(selected.SHA256)), errSelectionInvalid)
	refuse("relative path", with("tunnel-client", selected.SHA256), errSelectionInvalid)
	refuse("nul path", with(file+"\x00", selected.SHA256), errSelectionInvalid)
	refuse("other digest", with(file, strings.Repeat("0", 64)), errSelectionStale)
	refuse("other spelling", with(directory+"//tunnel-client", selected.SHA256), errSelectionStale)
	alias := filepath.Join(directory, "alias")
	must(t, os.Symlink(file, alias))
	refuse("alias", with(alias, selected.SHA256), errSelectionStale)
	refuse("absent", with(filepath.Join(directory, "absent"), selected.SHA256), errExecutableUnsafe)
	refuse("directory", with(directory, selected.SHA256), errExecutableUnsafe)
	dangling := filepath.Join(directory, "dangling")
	must(t, os.Symlink(filepath.Join(directory, "absent"), dangling))
	refuse("dangling alias", with(dangling, selected.SHA256), errExecutableUnsafe)
	pipe := filepath.Join(directory, "pipe")
	must(t, syscall.Mkfifo(pipe, 0o700))
	refuse("pipe", with(pipe, selected.SHA256), errExecutableUnsafe)
	for name, mode := range map[string]os.FileMode{"not executable": 0o600, "group writable": 0o775, "world writable": 0o757} {
		must(t, os.Chmod(file, mode))
		refuse(name, selected, errExecutableUnsafe)
	}
	must(t, os.Chmod(file, 0o755))
	must(t, os.Truncate(file, 0))
	refuse("empty", selected, errExecutableUnsafe)
	// Sparse: nothing is read, the size alone refuses it.
	must(t, os.Truncate(file, maximumExecutableBytes+1))
	refuse("oversized", selected, errExecutableUnsafe)
}

func TestSameFileComparesEveryIdentityField(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "file")
	must(t, os.WriteFile(file, []byte("x"), 0o700))
	before := statOf(t, file)
	if !sameFile(before, before) || !safeExecutable(before) {
		t.Fatal("a file differs from itself")
	}
	must(t, os.Chmod(file, 0o500))
	if sameFile(before, statOf(t, file)) {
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
	must(t, unix.Lstat(path, &info))
	return info
}
