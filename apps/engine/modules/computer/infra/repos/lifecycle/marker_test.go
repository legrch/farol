//go:build darwin || linux

package lifecycle

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Only a whole private marker counts, a Stop's apart, and only a missing one
// reads as absent.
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

// A Stop cut short by its write stands: it is neither written over nor taken
// for absent, and the owner's start removes it like a whole one.
// A preparation that a write cut short can be revoked and admits nobody. One
// that is not private, or holds anything else, is refused to both.
func TestOnlyARevocationTakesAPreparationCutShort(t *testing.T) {
	repo := fixture(t)
	if err := repo.Ensure(); err != nil {
		t.Fatal(err)
	}
	name := domain.Prepared(strings.Repeat("a", 64))
	path := filepath.Join(repo.directory, name)
	if there, err := repo.Revocable(name); there || err != nil {
		t.Fatal("one that is not there", there, err)
	}
	for _, content := range []string{"", "1", domain.Content} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if there, err := repo.Revocable(name); !there || err != nil {
			t.Fatalf("%q cannot be revoked: %v", content, err)
		}
		if _, err := repo.Marker(name); (err == nil) != (content == domain.Content) {
			t.Fatalf("%q read as a marker: %v", content, err)
		}
	}
	if err := os.WriteFile(path, []byte("2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if there, err := repo.Revocable(name); there || !errors.Is(err, domain.ErrMarker) {
		t.Fatal("a foreign one", there, err)
	}
	if err := errors.Join(os.WriteFile(path, nil, 0o600), os.Chmod(path, 0o644)); err != nil {
		t.Fatal(err)
	}
	if there, err := repo.Revocable(name); there || !errors.Is(err, domain.ErrMarker) {
		t.Fatal("a public one", there, err)
	}
}

func TestAStopCutShortStands(t *testing.T) {
	repo := fixture(t)
	if err := repo.Ensure(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo.directory, domain.Stopping)
	for _, content := range []string{"", "1"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if there, err := repo.Marker(domain.Stopping); !there || err != nil {
			t.Fatal(content, there, err)
		}
		if created, err := repo.Mark(domain.Stopping); created || err != nil {
			t.Fatal(content, created, err)
		}
		if raw, err := os.ReadFile(path); err != nil || string(raw) != content {
			t.Fatal("not left as it was", string(raw), err)
		}
		if err := repo.Resume(); err != nil {
			t.Fatal(content, err)
		}
		if there, err := repo.Marker(domain.Stopping); there || err != nil {
			t.Fatal(content, "stands after its removal", there, err)
		}
	}
	for _, content := range []string{"2", "1\n\n"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if there, err := repo.Marker(domain.Stopping); there || !errors.Is(err, domain.ErrMarker) {
			t.Fatal(content, there, err)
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
	refused, durable, syncs := errors.New("sync refused"), repo.sync, 0
	// The content is durable and the name is not: it may be there.
	repo.sync = func(fd int) error {
		if syncs++; syncs == 2 {
			return refused
		}
		return durable(fd)
	}
	created, err := repo.Mark("n")
	if created || !errors.Is(err, refused) || failure.Of(err) != failure.Unknown {
		t.Fatal(created, err)
	}
	repo.sync = func(int) error { return refused }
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

// A marker whose write failed takes its name only where it closes admission.
// Nobody is admitted by one that was taken back, and nothing is left of it.
func TestAMarkerThatFailedItsWriteOnlyEverClosesAdmission(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for name, published := range map[string]bool{
		domain.Stopping:         true,
		domain.Revoked(digest):  true,
		domain.Prepared(digest): false,
		domain.Instance("00000000-0000-4000-8000-000000000001"): false,
	} {
		repo := fixture(t)
		if err := repo.Ensure(); err != nil {
			t.Fatal(err)
		}
		refused := errors.New("sync refused")
		durable, syncs := repo.sync, 0
		repo.sync = func(fd int) error {
			if syncs++; syncs == 1 {
				return refused
			}
			return durable(fd)
		}
		created, err := repo.Mark(name)
		want := failure.Unknown
		if !published {
			want = failure.Of(refused)
		}
		if created || !errors.Is(err, refused) || failure.Of(err) != want {
			t.Fatal(name, created, err)
		}
		entries, err := repo.Entries()
		if err != nil {
			t.Fatal(err)
		}
		if published && !slices.Equal(entries, []string{name}) || !published && len(entries) != 0 {
			t.Fatal(name, "left", entries)
		}
	}
}

// A reader that runs beside the writer sees no marker or a whole one. The
// writer is held where it makes the bytes durable, the latest point at which
// the name may still be missing.
func TestAMarkerHasItsNameOnlyWhenItIsWritten(t *testing.T) {
	repo := fixture(t)
	if err := repo.Ensure(); err != nil {
		t.Fatal(err)
	}
	reader, err := New(repo.root)
	if err != nil {
		t.Fatal(err)
	}
	held, durable := false, repo.sync
	repo.sync = func(fd int) error {
		if !held {
			held = true
			if there, err := reader.Marker(domain.Stopping); there || err != nil {
				t.Error("a reader beside the writer", there, err)
			}
		}
		return durable(fd)
	}
	for _, want := range []bool{true, false} {
		if created, err := repo.Mark(domain.Stopping); created != want || err != nil {
			t.Fatal(created, err)
		}
		if there, err := reader.Marker(domain.Stopping); !there || err != nil {
			t.Fatal(there, err)
		}
	}
	if entries, err := repo.Entries(); err != nil || !slices.Equal(entries, []string{domain.Stopping}) {
		t.Fatal("the writer left something beside the marker", entries, err)
	}
}

// publishesOnce holds the rename of either system to its two answers.
func publishesOnce(t *testing.T) {
	t.Helper()
	directory := t.TempDir()
	for _, name := range []string{"first", "second"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := unix.Open(directory, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := unix.Close(dir); err != nil {
			t.Error(err)
		}
	}()
	if err := publish(dir, "first", "marker"); err != nil {
		t.Fatal(err)
	}
	if err := publish(dir, "second", "marker"); !errors.Is(err, unix.EEXIST) {
		t.Fatal("a taken name", err)
	}
	for name, want := range map[string]string{"marker": "first", "second": "second"} {
		if raw, err := os.ReadFile(filepath.Join(directory, name)); err != nil || string(raw) != want {
			t.Fatal(name, string(raw), err)
		}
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
