//go:build darwin || linux

package operation

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// The shared journal's own directory is closed to others again; an attempt lies
// in the state directory, which is refused as it is.
func TestADirectoryThatOthersCanReach(t *testing.T) {
	r, state := ledger(t)
	must(t, r.Save(background, shared, in(operation.Prepared), nil))
	directory := filepath.Join(state, "chatgpt-task-journal")
	must(t, os.Chmod(directory, 0o755))
	_, found, err := r.Load(background, shared)
	must(t, err)
	if info, err := os.Lstat(directory); !found || err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal(found, err)
	}
	must(t, os.Chmod(state, 0o755))
	if _, _, err := r.Load(background, deep); !errors.Is(err, repo.ErrOperationUnsafe) {
		t.Fatal(err)
	}
	if err := r.Save(background, deep, in(operation.Prepared), nil); !errors.Is(err, repo.ErrOperationUnsaved) || !errors.Is(err, repo.ErrOperationUnsafe) {
		t.Fatal(err)
	}
	if info, err := os.Lstat(state); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatal("repaired", err)
	}
}

func TestADirectoryThatIsNone(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, directory string){
		"a symlink": func(t *testing.T, directory string) {
			must(t, os.Mkdir(directory+".real", 0o700))
			must(t, os.Symlink(directory+".real", directory))
		},
		"a file": func(t *testing.T, directory string) { must(t, os.WriteFile(directory, nil, 0o600)) },
	} {
		r, state := ledger(t)
		must(t, os.MkdirAll(state, 0o700))
		spoil(t, filepath.Join(state, "chatgpt-task-journal"))
		if _, _, err := r.Load(background, shared); !errors.Is(err, repo.ErrOperationUnsafe) {
			t.Error(name, err)
		}
	}
}

func TestOnlyAPrivateFileIsRead(t *testing.T) {
	for name, c := range map[string]struct {
		spoil func(t *testing.T, file string)
		want  error
	}{
		"readable by others": {func(t *testing.T, file string) { must(t, os.Chmod(file, 0o604)) }, repo.ErrOperationUnsafe},
		"a second link":      {func(t *testing.T, file string) { must(t, os.Link(file, file+".link")) }, repo.ErrOperationUnsafe},
		"a symlink": {func(t *testing.T, file string) {
			must(t, os.Rename(file, file+".real"))
			must(t, os.Symlink(file+".real", file))
		}, repo.ErrOperationUnsafe},
		"a directory": {func(t *testing.T, file string) {
			must(t, os.Remove(file))
			must(t, os.Mkdir(file, 0o700))
		}, repo.ErrOperationUnsafe},
		// Refused without waiting for a writer.
		"a pipe": {func(t *testing.T, file string) {
			must(t, os.Remove(file))
			must(t, unix.Mkfifo(file, 0o600))
		}, repo.ErrOperationUnsafe},
		"past the read bound": {func(t *testing.T, file string) {
			must(t, os.WriteFile(file, make([]byte, operation.RecordBytes+1), 0o600))
		}, repo.ErrOperationCorrupt},
	} {
		r, state := ledger(t)
		must(t, r.Save(background, shared, in(operation.Prepared), nil))
		c.spoil(t, path(state, shared))
		if _, found, err := r.Load(background, shared); found || !errors.Is(err, c.want) {
			t.Error(name, err)
		}
		// Persist does not judge the content, only what it would sync.
		if err := r.Persist(background, shared); c.want == repo.ErrOperationUnsafe && !errors.Is(err, repo.ErrOperationUnknown) {
			t.Error(name, "persisted", err)
		}
	}
}

func TestAnAbsentDirectoryIsNotListed(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "absent")
	if held, err := openFolder(directory, listed); held != nil || !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestADirectoryThatMovedIsNotWritten(t *testing.T) {
	r, state := ledger(t)
	directory := filepath.Join(state, "chatgpt-task-journal")
	fault(r, "sync temporary", func() error {
		must(t, os.Rename(directory, directory+".moved"))
		must(t, os.Mkdir(directory, 0o700))
		return nil
	})
	err := r.Save(background, shared, in(operation.Prepared), nil)
	if !errors.Is(err, repo.ErrOperationUnsaved) || !errors.Is(err, repo.ErrOperationUnsafe) || stored(t, state, shared) != "" {
		t.Fatal(err)
	}
}

// A directory that moves while the record is committed takes the record with it:
// no reader finds it, so neither the save nor a later sync may answer done.
func TestADirectoryThatMovesDuringTheCommit(t *testing.T) {
	for _, step := range []string{"rename", "renamed", "sync"} {
		for _, journal := range []operation.Journal{shared, deep} {
			r, state := ledger(t)
			directory := filepath.Dir(path(state, journal))
			fault(r, step, func() error {
				must(t, os.Rename(directory, directory+".moved"))
				must(t, os.Mkdir(directory, 0o700))
				return nil
			})
			err := r.Save(background, journal, in(operation.Intended), nil)
			if !errors.Is(err, repo.ErrOperationUnknown) || errors.Is(err, repo.ErrOperationUnsaved) || stored(t, state, journal) != "" {
				t.Error(step, journal, err)
			}
		}
	}
	for _, step := range []string{"flush", "sync"} {
		r, state := ledger(t)
		directory := filepath.Dir(path(state, shared))
		must(t, r.Save(background, shared, in(operation.Intended), nil))
		fault(r, step, func() error {
			must(t, os.Rename(directory, directory+".moved"))
			must(t, os.Mkdir(directory, 0o700))
			return nil
		})
		if err := r.Persist(background, shared); !errors.Is(err, repo.ErrOperationUnknown) {
			t.Error("persist", step, err)
		}
	}
}
