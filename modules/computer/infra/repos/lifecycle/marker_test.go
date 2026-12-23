//go:build darwin || linux

package lifecycle

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	domain "github.com/legrch/farol/modules/computer/domain/lifecycle"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// Only a whole private marker counts, and only a missing one reads as absent.
func TestWhatIsNotAWholeMarkerIsNeverAbsent(t *testing.T) {
	repo := fixture(t)
	if there, err := repo.Marker("m"); there || err != nil {
		t.Fatal("no directory", there, err)
	}
	if err := repo.Ensure(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo.directory, "m")
	for name, spoil := range map[string]func() error{
		"empty":     func() error { return os.WriteFile(path, nil, 0o600) },
		"half":      func() error { return os.WriteFile(path, []byte("1"), 0o600) },
		"longer":    func() error { return os.WriteFile(path, []byte("1\n\n"), 0o600) },
		"other":     func() error { return os.WriteFile(path, []byte("2\n"), 0o600) },
		"public":    func() error { return errors.Join(os.WriteFile(path, []byte("1\n"), 0o600), os.Chmod(path, 0o640)) },
		"directory": func() error { return os.Mkdir(path, 0o700) },
		"pipe":      func() error { return unix.Mkfifo(path, 0o600) },
		"link": func() error {
			target := filepath.Join(repo.root, "target")
			return errors.Join(os.WriteFile(target, []byte("1\n"), 0o600), os.Symlink(target, path))
		},
		"hard link": func() error {
			return errors.Join(os.WriteFile(path, []byte("1\n"), 0o600), os.Link(path, path+"2"))
		},
	} {
		if err := spoil(); err != nil {
			t.Fatal(name, err)
		}
		if there, err := repo.Marker("m"); there || !errors.Is(err, domain.ErrMarker) {
			t.Fatal(name, there, err)
		}
		if created, err := repo.Mark("m"); created || err == nil {
			t.Fatal(name, "replaced", created, err)
		}
		if _, err := os.Lstat(path); err != nil {
			t.Fatal(name, "not left where it was", err)
		}
		if err := errors.Join(os.RemoveAll(path), os.RemoveAll(path+"2")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMarkIsDurableOnceAndUnknownWhenItMayBeThere(t *testing.T) {
	repo := fixture(t)
	if err := repo.Ensure(); err != nil {
		t.Fatal(err)
	}
	if created, err := repo.Mark("m"); !created || err != nil {
		t.Fatal(created, err)
	}
	if created, err := repo.Mark("m"); created || err != nil {
		t.Fatal(created, err)
	}
	refused := errors.New("sync refused")
	repo.sync = func(int) error { return refused }
	created, err := repo.Mark("n")
	if created || !errors.Is(err, refused) || failure.Of(err) != failure.Unknown {
		t.Fatal(created, err)
	}
	if err := repo.Sync(); !errors.Is(err, refused) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	if err := repo.Unmark("m"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Unmark("m"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestResumeRemovesEitherFormOfTheStoppingMarker(t *testing.T) {
	repo := fixture(t)
	if err := repo.Ensure(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo.directory, domain.Stopping)
	for _, make := range []func() error{
		func() error { _, err := repo.Mark(domain.Stopping); return err },
		func() error { return os.Mkdir(path, 0o700) },
	} {
		if err := make(); err != nil {
			t.Fatal(err)
		}
		if there, err := repo.Marker(domain.Stopping); !there || err != nil {
			t.Fatal(there, err)
		}
		if err := repo.Resume(); err != nil {
			t.Fatal(err)
		}
		if there, err := repo.Marker(domain.Stopping); there || err != nil {
			t.Fatal(there, err)
		}
	}
}

// A marker that was made or removed is unknown whatever fails after it, the
// closing of the directory included.
func TestAMarkerChangeWhoseDirectoryCannotBeClosedIsUnknown(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*Repo) error
		left   string
		gone   bool
	}{
		"mark": {change: func(r *Repo) error { _, err := r.Mark("made"); return err }, left: "made"},
		"unmark": {change: func(r *Repo) error { return r.Unmark(domain.Stopping) },
			left: domain.Stopping, gone: true},
		"resume": {change: func(r *Repo) error { return r.Resume() }, left: domain.Stopping, gone: true},
	} {
		t.Run(name, func(t *testing.T) {
			repo := fixture(t)
			if err := repo.Ensure(); err != nil {
				t.Fatal(err)
			}
			if _, err := repo.Mark(domain.Stopping); err != nil {
				t.Fatal(err)
			}
			failed := errors.New("close")
			repo.close = func(fd int) error { return errors.Join(unix.Close(fd), failed) }
			if err := test.change(repo); !errors.Is(err, failed) || failure.Of(domain.Refused(err)) != failure.Unknown {
				t.Fatal(err)
			}
			_, err := os.Lstat(filepath.Join(repo.directory, test.left))
			if test.gone != errors.Is(err, fs.ErrNotExist) {
				t.Fatal("the change is not on the disk", err)
			}
		})
	}
}
