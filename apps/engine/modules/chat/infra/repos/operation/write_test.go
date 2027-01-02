package operation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// faulty is a folder that reports every step and lets one be changed. A process
// that died at a step does nothing from then on.
type faulty struct {
	folder
	at   string
	act  func() error
	dead bool
	seen *[]string
}

var errDead = errors.New("the process died")

func (f *faulty) step(name string) error {
	if f.dead {
		return errDead
	}
	if f.seen != nil {
		*f.seen = append(*f.seen, name)
	}
	if name != f.at {
		return nil
	}
	err := f.act()
	if errors.Is(err, errDead) {
		f.dead = true
	}
	return err
}

func (f *faulty) named() error {
	if err := f.step("named"); err != nil {
		return err
	}
	return f.folder.named()
}

func (f *faulty) stat(name string) (entry, error) {
	at := "stat"
	if strings.HasSuffix(name, ".tmp") {
		at = "stat temporary"
	}
	if err := f.step(at); err != nil {
		return entry{}, err
	}
	return f.folder.stat(name)
}

func (f *faulty) create(name string) (file, error) {
	if err := f.step("create"); err != nil {
		return nil, err
	}
	created, err := f.folder.create(name)
	return faultyFile{f, created}, err
}

func (f *faulty) rename(from, to string) error {
	if err := f.step("rename"); err != nil {
		return err
	}
	if err := f.folder.rename(from, to); err != nil {
		return err
	}
	return f.step("renamed")
}

func (f *faulty) remove(name string) error {
	if f.dead {
		return errDead
	}
	return f.folder.remove(name)
}

func (f *faulty) flush(name string) error {
	if err := f.step("flush"); err != nil {
		return err
	}
	return f.folder.flush(name)
}

func (f *faulty) sync() error {
	if err := f.step("sync"); err != nil {
		return err
	}
	return f.folder.sync()
}

type faultyFile struct {
	owner *faulty
	file
}

func (f faultyFile) Write(data []byte) (int, error) {
	if err := f.owner.step("write"); err != nil {
		return 0, err
	}
	return f.file.Write(data)
}

func (f faultyFile) Sync() error {
	if err := f.owner.step("sync temporary"); err != nil {
		return err
	}
	return f.file.Sync()
}

func (f faultyFile) Close() error {
	err := f.file.Close()
	if failed := f.owner.step("close"); failed != nil {
		return failed
	}
	return err
}

// fault changes one step of every folder the repository opens from now on.
func fault(r *Repo, at string, act func() error) *[]string {
	open, seen := r.open, new([]string)
	r.open = func(directory string) (folder, error) {
		held, err := open(directory)
		if err != nil {
			return nil, err
		}
		return &faulty{
			folder: held,
			at:     at,
			act:    act,
			seen:   seen,
		}, nil
	}
	return seen
}

type hold struct {
	verify func() error
}

func (h hold) Verify() error { return h.verify() }

// The order is the TypeScript journal's: the temporary file is whole and durable
// before the hold is verified, and the directory is synced after the rename.
func TestSaveWritesInItsOrder(t *testing.T) {
	r, _ := ledger(t)
	seen := fault(r, "", nil)
	verified := hold{func() error { *seen = append(*seen, "verify"); return nil }}
	must(t, r.SaveOperation(background, repoport.SaveOperationParams{
		Next: in(operation.Prepared),
		Hold: verified,
	}))
	want := []string{
		"stat", "create", "write", "sync temporary", "close", "stat temporary",
		"verify", "named", "rename", "renamed", "sync", "named",
	}
	if !slices.Equal(*seen, want) {
		t.Fatal(*seen)
	}
}

// Every step that can fail says whether the old record is certainly still there,
// and a process that dies at it leaves a whole record.
func TestEveryStepOfASave(t *testing.T) {
	old, next := in(operation.Prepared), in(operation.Intended)
	full := errors.New("full")
	for _, c := range []struct {
		step    string
		verdict error
		landed  bool
	}{
		{"stat", repoport.ErrOperationUnsaved, false},
		{"create", repoport.ErrOperationUnsaved, false},
		{"write", repoport.ErrOperationUnsaved, false},
		{"sync temporary", repoport.ErrOperationUnsaved, false},
		{"close", repoport.ErrOperationUnsaved, false},
		{"stat temporary", repoport.ErrOperationUnsaved, false},
		{"named", repoport.ErrOperationUnsaved, false},
		{"rename", repoport.ErrOperationUnsaved, false},
		{"renamed", repoport.ErrOperationUnknown, true},
		{"sync", repoport.ErrOperationUnknown, true},
	} {
		for _, cause := range []error{full, errDead} {
			r, state := ledger(t)
			must(t, r.SaveOperation(background, repoport.SaveOperationParams{
				Next: old,
				Hold: nil,
			}))
			fault(r, c.step, func() error { return cause })
			err := r.SaveOperation(background, repoport.SaveOperationParams{
				Next: next,
				Hold: nil,
			})
			// A dead process gives no answer; only what it left is judged.
			if cause == full {
				other := repoport.ErrOperationUnknown
				if c.verdict == other {
					other = repoport.ErrOperationUnsaved
				}
				if !errors.Is(err, c.verdict) || errors.Is(err, other) || !errors.Is(err, full) {
					t.Error(c.step, err)
				}
			}
			want := old
			if c.landed {
				want = next
			}
			// A restart reads one whole record, and no temporary file as one.
			restarted, newErr := New(state)
			must(t, newErr)
			back, loadErr := restarted.FindOperation(background)
			found := back != nil
			if loadErr != nil || !found || *back != want {
				t.Error(c.step, cause, back, found, loadErr)
			}
			strays, globErr := filepath.Glob(filepath.Join(state, "chatgpt-task-journal", ".*.tmp"))
			must(t, globErr)
			if cause == full && len(strays) != 0 {
				t.Error(c.step, "left", strays)
			}
		}
	}
}

func TestAHoldThatDoesNotVerifyWritesNothing(t *testing.T) {
	r, state := ledger(t)
	lost := errors.New("lost")
	err := r.SaveOperation(background, repoport.SaveOperationParams{
		Next: in(operation.Prepared),
		Hold: hold{func() error { return lost }},
	})
	if !errors.Is(err, repoport.ErrOperationUnsaved) || !errors.Is(err, lost) || stored(t, state) != "" {
		t.Fatal(err)
	}
}

func TestACallerThatGivesUpBeforeTheRenameWritesNothing(t *testing.T) {
	r, state := ledger(t)
	ctx, cancel := context.WithCancel(background)
	gone := hold{func() error { cancel(); return nil }}
	if err := r.SaveOperation(ctx, repoport.SaveOperationParams{
		Next: in(operation.Prepared),
		Hold: gone,
	}); !errors.Is(err, repoport.ErrOperationUnsaved) || stored(t, state) != "" {
		t.Fatal(err)
	}
}

// A rename that failed and took our file with it proves neither state.
func TestARenameThatLostTheTemporaryFileIsUnknown(t *testing.T) {
	r, state := ledger(t)
	fault(r, "rename", func() error {
		strays, err := filepath.Glob(filepath.Join(state, "chatgpt-task-journal", ".*.tmp"))
		must(t, err)
		must(t, os.Remove(strays[0]))
		return errors.New("gone")
	})
	if err := r.SaveOperation(background, repoport.SaveOperationParams{
		Next: in(operation.Prepared),
		Hold: nil,
	}); !errors.Is(err, repoport.ErrOperationUnknown) {
		t.Fatal(err)
	}
}

func TestSaveReplacesOnlyAPrivateFile(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, file string){
		"readable by others": func(t *testing.T, file string) { must(t, os.Chmod(file, 0o640)) },
		"a second link":      func(t *testing.T, file string) { must(t, os.Link(file, file+".link")) },
		"a symlink": func(t *testing.T, file string) {
			must(t, os.Rename(file, file+".real"))
			must(t, os.Symlink(file+".real", file))
		},
	} {
		r, state := ledger(t)
		must(t, r.SaveOperation(background, repoport.SaveOperationParams{
			Next: in(operation.Prepared),
			Hold: nil,
		}))
		spoil(t, path(state))
		before := stored(t, state)
		err := r.SaveOperation(background, repoport.SaveOperationParams{
			Next: in(operation.Intended),
			Hold: nil,
		})
		if !errors.Is(err, repoport.ErrOperationUnsaved) || !errors.Is(err, repoport.ErrOperationUnsafe) || stored(t, state) != before {
			t.Error(name, err)
		}
	}
}

func TestSaveRefusesWhatNoJournalHolds(t *testing.T) {
	r, state := ledger(t)
	record := in("sent")
	if err := r.SaveOperation(background, repoport.SaveOperationParams{
		Next: record,
		Hold: nil,
	}); !errors.Is(err, repoport.ErrOperationUnsaved) || !errors.Is(err, errRecord) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(state); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("touched the disk", err)
	}
}

// A directory made by this call, by a read, by the lease or by a process that
// died is durable only once its parent is synced. Save does that before it
// replaces anything, and Persist before it answers done.
func TestTheDirectoriesThatLeadToAJournalAreSynced(t *testing.T) {
	full := errors.New("full")
	{
		r, state := ledger(t)
		want := []string{state, filepath.Dir(state)}
		seen := fault(r, "", nil)
		settle := r.settle
		r.settle = func(directory string) error {
			*seen = append(*seen, directory)
			return settle(directory)
		}
		// In this order: there is nothing to persist before the save.
		for _, step := range []struct {
			call string
			run  func() error
		}{
			{"save", func() error {
				return r.SaveOperation(background, repoport.SaveOperationParams{
					Next: in(operation.Prepared),
					Hold: nil,
				})
			}},
			{"persist", func() error { return r.PersistOperation(background) }},
		} {
			call := step.call
			*seen = nil
			must(t, step.run())
			synced := slices.DeleteFunc(slices.Clone(*seen), func(step string) bool { return !filepath.IsAbs(step) })
			if !slices.Equal(synced, want) {
				t.Error(call, synced)
			}
			if at := slices.Index(*seen, "rename"); at >= 0 && at < slices.Index(*seen, want[len(want)-1]) {
				t.Error(call, "replaced before the sync", *seen)
			}
		}
		for _, failing := range want {
			before := stored(t, state)
			r.settle = func(directory string) error {
				if directory == failing {
					return full
				}
				return settle(directory)
			}
			err := r.SaveOperation(background, repoport.SaveOperationParams{
				Next: in(operation.Intended),
				Hold: nil,
			})
			if !errors.Is(err, repoport.ErrOperationUnsaved) || errors.Is(err, repoport.ErrOperationUnknown) || !errors.Is(err, full) {
				t.Error("save", err)
			}
			if stored(t, state) != before {
				t.Error("replaced")
			}
			if err := r.PersistOperation(background); !errors.Is(err, repoport.ErrOperationUnknown) || !errors.Is(err, full) {
				t.Error("persist", err)
			}
		}
	}
}

func TestSyncDirectoryNeedsTheDirectory(t *testing.T) {
	must(t, syncDirectory(t.TempDir()))
	if err := syncDirectory(filepath.Join(t.TempDir(), "absent")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
