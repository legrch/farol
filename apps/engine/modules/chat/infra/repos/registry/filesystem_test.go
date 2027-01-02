//go:build darwin || linux

package registry

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// spoilers turn a good file into something the app's own reader refuses to
// trust.
var spoilers = map[string]func(*testing.T, string){
	"readable by others": func(t *testing.T, target string) { must(t, os.Chmod(target, 0o640)) },
	"a second link":      func(t *testing.T, target string) { must(t, os.Link(target, target+".link")) },
	"a symlink": func(t *testing.T, target string) {
		must(t, os.Rename(target, target+".real"))
		must(t, os.Symlink(target+".real", target))
	},
	"a directory": func(t *testing.T, target string) {
		must(t, os.Remove(target))
		must(t, os.Mkdir(target, 0o700))
	},
	"a pipe": func(t *testing.T, target string) {
		must(t, os.Remove(target))
		must(t, unix.Mkfifo(target, 0o600))
	},
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestLoadRefusesAnUnsafeFile(t *testing.T) {
	for name, spoil := range spoilers {
		t.Run(name, func(t *testing.T) {
			r, target := profile(t)
			place(t, target, written(t, 1))
			spoil(t, target)
			if _, found, err := load(r, background); found || !errors.Is(err, repoport.ErrRegistryUnsafe) {
				t.Fatal(found, err)
			}
		})
	}
}

func TestTheDirectoryMustBeTheOwnersDirectory(t *testing.T) {
	for name, c := range map[string]struct {
		make func(*testing.T, string)
		want error
	}{
		"a file": {func(t *testing.T, directory string) { must(t, os.WriteFile(directory, nil, 0o600)) }, repoport.ErrRegistryUnsafe},
		"a symlink to a directory": {func(t *testing.T, directory string) {
			must(t, os.Mkdir(directory+".real", 0o700))
			must(t, os.Symlink(directory+".real", directory))
		}, repoport.ErrRegistryUnsafe},
		"under a file": {func(t *testing.T, directory string) {
			must(t, os.Remove(filepath.Dir(directory)))
			must(t, os.WriteFile(filepath.Dir(directory), nil, 0o600))
		}, repoport.ErrRegistryUnreadable},
	} {
		t.Run(name, func(t *testing.T) {
			r, target := profile(t)
			must(t, os.MkdirAll(filepath.Dir(filepath.Dir(target)), 0o700))
			c.make(t, filepath.Dir(target))
			if _, found, err := load(r, background); found || !errors.Is(err, c.want) {
				t.Fatal(found, err)
			}
			err := save(r, background, state(1), stored, nil)
			check(t, err, notSaved)
			if !errors.Is(err, c.want) {
				t.Fatal(err)
			}
		})
	}
}

// As the store does, the access of others to the directory is taken back.
func TestAnOpenDirectoryIsClosedToOthers(t *testing.T) {
	r, target := profile(t)
	place(t, target, written(t, 1))
	directory := filepath.Dir(target)
	must(t, os.Chmod(directory, 0o755))
	if _, found, err := load(r, background); !found || err != nil {
		t.Fatal(found, err)
	}
	if info, err := os.Stat(directory); err != nil || info.Mode() != os.ModeDir|0o700 {
		t.Fatal(info.Mode(), err)
	}
}

// The mask of the process takes no bit from the stored file.
func TestTheStoredModeIgnoresTheMask(t *testing.T) {
	r, target := profile(t)
	must(t, os.MkdirAll(filepath.Dir(target), 0o700))
	mask := unix.Umask(0o277)
	err := save(r, background, state(1), stored, nil)
	unix.Umask(mask)
	must(t, err)
	if info, err := os.Stat(target); err != nil || info.Mode() != 0o600 {
		t.Fatal(info.Mode(), err)
	}
}

func TestTheReadBound(t *testing.T) {
	data := written(t, 1)
	for size, want := range map[int]error{
		maxBytes:     nil,
		maxBytes + 1: repoport.ErrRegistryCorrupt,
	} {
		r, target := profile(t)
		place(t, target, append(bytes.Repeat([]byte{' '}, size-len(data)), data...))
		if _, found, err := load(r, background); found != (want == nil) || !errors.Is(err, want) {
			t.Fatal(size, found, err)
		}
	}
}
