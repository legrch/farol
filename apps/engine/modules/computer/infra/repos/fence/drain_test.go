//go:build darwin || linux

package fence

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	"github.com/legrch/farol/pkg/descriptor"
)

func TestDrainHoldsBothExclusionsAndReleases(t *testing.T) {
	ctx := context.Background()
	repo := fixture(t)
	d, err := ForDrain(repo.root, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(repo.root); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	mutation, err := d.Mutation(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	admission, busy, err := d.Admission(ctx, true)
	if err != nil || busy {
		t.Fatal(busy, err)
	}
	if err := d.Check(); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Mutation(ctx, 0); !errors.Is(err, domain.ErrHeld) {
		t.Fatal(err)
	}
	if lock, busy, err := repo.Admission(ctx, false); err != nil || !busy || lock != nil {
		t.Fatal(lock, busy, err)
	}
	if err := admission.Release(); err != nil {
		t.Fatal(err)
	}
	if err := d.Check(); err == nil {
		t.Fatal("check accepted released admission")
	}
	if err := mutation.Release(); err != nil {
		t.Fatal(err)
	}
	if err := d.Check(); err == nil {
		t.Fatal("check accepted released mutation")
	}
	m, err := repo.Mutation(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Release(); err != nil {
		t.Fatal(err)
	}
	a, busy, err := repo.Admission(ctx, true)
	if err != nil || busy {
		t.Fatal(busy, err)
	}
	if err := a.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestDrainRejectsReplacedHeldPaths(t *testing.T) {
	for _, name := range []string{"root", "mutation", "directory", "admission"} {
		t.Run(name, func(t *testing.T) {
			repo := fixture(t)
			d, err := ForDrain(repo.root, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			mutation, err := d.Mutation(context.Background(), 0)
			if err != nil {
				t.Fatal(err)
			}
			admission, busy, err := d.Admission(context.Background(), true)
			if err != nil || busy {
				t.Fatal(busy, err)
			}
			if err := d.Check(); err != nil {
				t.Fatal(err)
			}
			path := map[string]string{
				"root": repo.root, "mutation": repo.mutation,
				"directory": repo.directory, "admission": filepath.Join(repo.directory, domain.Admission),
			}[name]
			old := path + ".original"
			if err := os.Rename(path, old); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = os.RemoveAll(path)
				if err := os.Rename(old, path); err != nil {
					t.Error(err)
				}
			}()
			if name == "admission" {
				put(t, path, "foreign", 0o600)
			} else if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := d.Check(); err == nil {
				t.Fatal("check accepted replacement")
			}
			if _, _, err := d.Entries(); err == nil {
				t.Fatal("read through displaced lock")
			}
			_ = admission.Release()
			err = mutation.Release()
			if name == "mutation" {
				if err == nil {
					t.Fatal("released foreign mutation directory")
				}
				if info, statErr := os.Lstat(path); statErr != nil || !info.IsDir() {
					t.Fatal(info, statErr)
				}
			}
		})
	}
}

func TestDrainMutationRequiresPrivateCanonicalRoot(t *testing.T) {
	repo := fixture(t)
	if err := os.Chmod(repo.root, 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := ForDrain(repo.root, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Mutation(context.Background(), 0); err == nil {
		t.Fatal("accepted non-private root")
	}
	if _, err := os.Lstat(repo.mutation); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestDrainMutationRejectsRootReachedThroughSymlink(t *testing.T) {
	repo := fixture(t)
	link := filepath.Join(t.TempDir(), "root")
	if err := os.Symlink(repo.root, link); err != nil {
		t.Fatal(err)
	}
	d, err := ForDrain(link, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Mutation(context.Background(), 0); err == nil {
		t.Fatal("accepted root reached through symlink")
	}
	if _, err := os.Lstat(repo.mutation); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestDrainChecksOriginalProfileBeforeFirstWrite(t *testing.T) {
	r := fixture(t)
	refused := errors.New("changed")
	d, err := ForDrain(r.root, func() error { return refused })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Mutation(t.Context(), 0); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(r.root); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestDrainMarkerReadsNeverShareAListCursor(t *testing.T) {
	r := fixture(t)
	d, err := ForDrain(r.root, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	m, err := d.Mutation(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Release()
	a, busy, err := d.Admission(t.Context(), true)
	if err != nil || busy {
		t.Fatal(err, busy)
	}
	defer a.Release()
	for i := 0; i < 3; i++ {
		names, ok, err := d.Entries()
		if err != nil || !ok || len(names) != 1 || names[0] != domain.Admission {
			t.Fatal(names, ok, err)
		}
	}
}

func TestDrainDoesNotReplaceAnExistingMutation(t *testing.T) {
	r := fixture(t)
	held, err := r.Mutation(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	before, err := os.Lstat(r.mutation)
	if err != nil {
		t.Fatal(err)
	}
	d, err := ForDrain(r.root, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Mutation(t.Context(), 0); !errors.Is(err, domain.ErrHeld) {
		t.Fatal(err)
	}
	after, err := os.Lstat(r.mutation)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("original lock replaced", err)
	}
	if entries, err := os.ReadDir(r.root); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}

func TestDrainNeverAdoptsReplacementAtPublication(t *testing.T) {
	r := fixture(t)
	d, err := ForDrain(r.root, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	var foreign os.FileInfo
	d.publish = func(dir int, temporary, name string) error {
		if err := descriptor.RenameNew(dir, temporary, name); err != nil {
			return err
		}
		if err := os.Rename(r.mutation, r.mutation+".prior"); err != nil {
			return err
		}
		if err := os.Mkdir(r.mutation, 0700); err != nil {
			return err
		}
		var err error
		foreign, err = os.Lstat(r.mutation)
		return err
	}
	if lock, err := d.Mutation(t.Context(), 0); err == nil || lock != nil {
		t.Fatal("acquired another owner's lock")
	}
	after, err := os.Lstat(r.mutation)
	if err != nil || foreign == nil || !os.SameFile(after, foreign) {
		t.Fatal("lost foreign directory", err)
	}
}

func TestDrainOnlyLendsItsOwnEmptyMutation(t *testing.T) {
	for _, change := range []string{"nonempty", "replaced", "released"} {
		t.Run(change, func(t *testing.T) {
			r := fixture(t)
			d, err := ForDrain(r.root, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.MutationDirectory(t.Context(), func(context.Context) error { return nil }); err == nil {
				t.Fatal("lent before acquisition")
			}
			m, err := d.Mutation(t.Context(), 0)
			if err != nil {
				t.Fatal(err)
			}
			a, busy, err := d.Admission(t.Context(), true)
			if busy || err != nil {
				t.Fatal(busy, err)
			}
			held, err := d.MutationDirectory(t.Context(), func(context.Context) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			defer held.Close()
			info, err := held.Stat()
			if err != nil {
				t.Fatal(err)
			}
			named, err := os.Lstat(r.mutation)
			if err != nil || !os.SameFile(info, named) || held.Name() != r.mutation {
				t.Fatal("wrong borrowed directory", err)
			}
			switch change {
			case "nonempty":
				if err := os.WriteFile(filepath.Join(r.mutation, "other"), []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			case "replaced":
				if err := os.Rename(r.mutation, r.mutation+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(r.mutation, 0700); err != nil {
					t.Fatal(err)
				}
			case "released":
				if err := errors.Join(a.Release(), m.Release()); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := d.MutationDirectory(t.Context(), func(context.Context) error { return nil }); err == nil {
				t.Fatal("lent questionable directory")
			}
			if change != "released" {
				_ = a.Release()
				if err := m.Release(); err == nil {
					t.Fatal("claimed removal")
				}
				if _, err := os.Stat(r.mutation); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestDrainRequiresBothOwners(t *testing.T) {
	r := fixture(t)
	good := func() error { return nil }
	if _, err := ForClosedDrain(r.root, nil, good); err == nil {
		t.Fatal("missing profile")
	}
	if _, err := ForClosedDrain(r.root, good, nil); err == nil {
		t.Fatal("missing lifetime")
	}
}
