//go:build darwin || linux

package operation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// The journal's own directory is closed to others again.
func TestADirectoryThatOthersCanReach(t *testing.T) {
	r, state := ledger(t)
	must(t, r.SaveOperation(background, repoport.SaveOperationParams{
		Next: in(operation.Prepared),
		Hold: nil,
	}))
	directory := filepath.Join(state, "chatgpt-task-journal")
	must(t, os.Chmod(directory, 0o755))
	storedRecord, err := r.FindOperation(background)
	found := storedRecord != nil
	must(t, err)
	if info, err := os.Lstat(directory); !found || err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal(found, err)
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
		if _, err := r.FindOperation(background); !errors.Is(err, repoport.ErrOperationUnsafe) {
			t.Error(name, err)
		}
	}
}

func TestOnlyAPrivateFileIsRead(t *testing.T) {
	for name, c := range map[string]struct {
		spoil func(t *testing.T, file string)
		want  error
	}{
		"readable by others": {func(t *testing.T, file string) { must(t, os.Chmod(file, 0o604)) }, repoport.ErrOperationUnsafe},
		"a second link":      {func(t *testing.T, file string) { must(t, os.Link(file, file+".link")) }, repoport.ErrOperationUnsafe},
		"a symlink": {func(t *testing.T, file string) {
			must(t, os.Rename(file, file+".real"))
			must(t, os.Symlink(file+".real", file))
		}, repoport.ErrOperationUnsafe},
		"a directory": {func(t *testing.T, file string) {
			must(t, os.Remove(file))
			must(t, os.Mkdir(file, 0o700))
		}, repoport.ErrOperationUnsafe},
		// Refused without waiting for a writer.
		"a pipe": {func(t *testing.T, file string) {
			must(t, os.Remove(file))
			must(t, unix.Mkfifo(file, 0o600))
		}, repoport.ErrOperationUnsafe},
		"past the read bound": {func(t *testing.T, file string) {
			must(t, os.WriteFile(file, make([]byte, operation.RecordBytes+1), 0o600))
		}, repoport.ErrOperationCorrupt},
	} {
		r, state := ledger(t)
		must(t, r.SaveOperation(background, repoport.SaveOperationParams{
			Next: in(operation.Prepared),
			Hold: nil,
		}))
		c.spoil(t, path(state))
		if storedRecord, err := r.FindOperation(background); storedRecord != nil || !errors.Is(err, c.want) {
			t.Error(name, err)
		}
		// Persist does not judge the content, only what it would sync.
		if err := r.PersistOperation(background); c.want == repoport.ErrOperationUnsafe && !errors.Is(err, repoport.ErrOperationUnknown) {
			t.Error(name, "persisted", err)
		}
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
	err := r.SaveOperation(background, repoport.SaveOperationParams{
		Next: in(operation.Prepared),
		Hold: nil,
	})
	if !errors.Is(err, repoport.ErrOperationUnsaved) || !errors.Is(err, repoport.ErrOperationUnsafe) || stored(t, state) != "" {
		t.Fatal(err)
	}
}

// A directory that moves while the record is committed takes the record with it:
// no reader finds it, so neither the save nor a later sync may answer done.
func TestADirectoryThatMovesDuringTheCommit(t *testing.T) {
	for _, step := range []string{"rename", "renamed", "sync"} {
		{
			r, state := ledger(t)
			directory := filepath.Dir(path(state))
			fault(r, step, func() error {
				must(t, os.Rename(directory, directory+".moved"))
				must(t, os.Mkdir(directory, 0o700))
				return nil
			})
			err := r.SaveOperation(background, repoport.SaveOperationParams{
				Next: in(operation.Intended),
				Hold: nil,
			})
			if !errors.Is(err, repoport.ErrOperationUnknown) || errors.Is(err, repoport.ErrOperationUnsaved) || stored(t, state) != "" {
				t.Error(step, err)
			}
		}
	}
	for _, step := range []string{"flush", "sync"} {
		r, state := ledger(t)
		directory := filepath.Dir(path(state))
		must(t, r.SaveOperation(background, repoport.SaveOperationParams{
			Next: in(operation.Intended),
			Hold: nil,
		}))
		fault(r, step, func() error {
			must(t, os.Rename(directory, directory+".moved"))
			must(t, os.Mkdir(directory, 0o700))
			return nil
		})
		if err := r.PersistOperation(background); !errors.Is(err, repoport.ErrOperationUnknown) {
			t.Error("persist", step, err)
		}
	}
}
