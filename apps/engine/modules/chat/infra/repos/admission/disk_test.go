//go:build darwin || linux

package admission

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/fake"
	"golang.org/x/sys/unix"
)

var (
	intentA = strings.Repeat("a", 64)
	intentB = strings.Repeat("b", 64)
)

var errInjected = errors.New("injected")

// The re-executed test binary is the second process: it dies at one step, or
// admits beside another child.
func TestMain(m *testing.M) {
	if root := os.Getenv(childRoot); root != "" {
		os.Exit(child(root))
	}
	os.Exit(m.Run())
}

func keyOf(name string) string {
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:])
}

func records(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "provider-turns")
}

// openNow measures retention by the host clock, which also times the files.
func openNow(t *testing.T, root string) *Repository {
	t.Helper()
	return openWith(t, root, clock.System{})
}

// openAt fixes the clock. Only a test that sets every modification time itself
// may use it.
func openAt(t *testing.T, root string, now time.Time) *Repository {
	t.Helper()
	return openWith(t, root, fake.Clock{At: now})
}

func openWith(t *testing.T, root string, source Clock) *Repository {
	t.Helper()
	store, err := New(root, source)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

// past is a modification time well outside the retention by the host clock.
func past() time.Time { return time.Now().Add(-retention - time.Hour) }

func fileOf(root, key string) string { return filepath.Join(root, key+".json") }

func admit(store *Repository, key, intent string) repo.TurnAdmission {
	return store.Admit(context.Background(), key, intent)
}

func release(store *Repository, key string) repo.TurnRelease {
	return store.Release(context.Background(), key)
}

// onDisk names what an interrupted write of intentA left behind.
func onDisk(t *testing.T, root, key string) string {
	t.Helper()
	content, err := os.ReadFile(fileOf(root, key))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "absent"
	case err != nil:
		t.Fatal(err)
	case string(content) == string(encode(intentA)):
		return "complete"
	case len(content) == 0:
		return "empty"
	case strings.HasPrefix(string(encode(intentA)), string(content)):
		return "partial"
	}
	return "other"
}

// intercept runs fault exactly at one step of the store's next calls. A fault
// that returns an error makes the step fail; one that kills the process never
// returns. The steps named after an effect run it first.
func intercept(store *Repository, step string, fault func() error) {
	real := store.system
	isDirectory := func(f *os.File) bool {
		info, err := f.Stat()
		return err == nil && info.IsDir()
	}
	switch step {
	case "directoryOpen":
		store.system.open = func(path string, flags int, mode uint32) (int, error) {
			if err := fault(); err != nil {
				return -1, err
			}
			return real.open(path, flags, mode)
		}
	case "open", "created":
		store.system.openat = func(directory int, name string, flags int, mode uint32) (int, error) {
			if flags&syscall.O_CREAT == 0 {
				return real.openat(directory, name, flags, mode)
			}
			if step == "open" {
				if err := fault(); err != nil {
					return -1, err
				}
			}
			fd, err := real.openat(directory, name, flags, mode)
			if step == "created" && err == nil {
				if failed := fault(); failed != nil {
					return -1, errors.Join(failed, syscall.Close(fd))
				}
			}
			return fd, err
		}
	case "write", "writePart":
		store.system.write = func(file *os.File, content []byte) (int, error) {
			written := 0
			if step == "writePart" {
				var err error
				if written, err = real.write(file, content[:20]); err != nil {
					return written, err
				}
			}
			if err := fault(); err != nil {
				return written, err
			}
			return real.write(file, content)
		}
	case "fileSync", "directorySync", "directorySynced":
		store.system.sync = func(file *os.File) error {
			if isDirectory(file) != (step != "fileSync") {
				return real.sync(file)
			}
			if step == "directorySynced" {
				if err := real.sync(file); err != nil {
					return err
				}
				return fault()
			}
			if err := fault(); err != nil {
				return err
			}
			return real.sync(file)
		}
	case "fileClose":
		store.system.close = func(file *os.File) error {
			if err := real.close(file); err != nil {
				return err
			}
			return fault()
		}
	case "unlink", "unlinked":
		store.system.unlinkat = func(directory int, name string, flags int) error {
			if step == "unlink" {
				if err := fault(); err != nil {
					return err
				}
				return real.unlinkat(directory, name, flags)
			}
			if err := real.unlinkat(directory, name, flags); err != nil {
				return err
			}
			return fault()
		}
	case "lock":
		store.system.flock = func(descriptor, how int) error {
			if err := fault(); err != nil {
				return err
			}
			return real.flock(descriptor, how)
		}
	case "lookup":
		store.system.fstatat = func(directory int, name string, stat *unix.Stat_t, flags int) error {
			if err := fault(); err != nil {
				return err
			}
			return real.fstatat(directory, name, stat, flags)
		}
	default:
		panic("unknown step " + step)
	}
}

// interceptAll fails every step of a "+" separated list.
func interceptAll(store *Repository, steps string) {
	for _, step := range strings.Split(steps, "+") {
		intercept(store, step, failing)
	}
}

func failing() error { return errInjected }

// sharedRecords is what tests/fixtures/provider-turn-records.json states about
// the records, which earlier versions wrote in TypeScript.
type sharedRecords struct {
	Record struct {
		FileMode, DirectoryMode string
		MaximumBytes            int
	}
	Vectors []struct {
		Name, Key, File, IntentSha256, Content string
	}
	Reading struct {
		IntentSha256 string
		Cases        []struct {
			Name, Kind, Mode string
			Content          *string
			Expect           repo.TurnAdmission
		}
	}
	Retention struct {
		Milliseconds int64
		Cases        []struct {
			Name, Expect    string
			AgeMilliseconds int64
		}
	}
	WriteFailures, ReleaseFailures []struct {
		Step, Disk string
		Repeat     repo.TurnAdmission
	}
}

func shared(t *testing.T) sharedRecords {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/provider-turn-records.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture sharedRecords
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Vectors) == 0 || len(fixture.Reading.Cases) == 0 || len(fixture.Retention.Cases) == 0 || len(fixture.WriteFailures) == 0 || len(fixture.ReleaseFailures) == 0 {
		t.Fatal("the shared fixture lost a section")
	}
	return fixture
}

func TestDirectoryIsCreatedPrivateAndRepaired(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state", "provider-turns")
	mode := func(path string) fs.FileMode {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()
	}
	if got := admit(openNow(t, root), keyOf("turn-a"), intentA); got != repo.TurnAdmitted {
		t.Fatal(got)
	}
	if mode(root) != 0o700 || mode(filepath.Dir(root)) != 0o700 {
		t.Fatal(mode(root), mode(filepath.Dir(root)))
	}
	for _, wrong := range []fs.FileMode{0o755, 0o500, 0} {
		if err := os.Chmod(root, wrong); err != nil {
			t.Fatal(err)
		}
		if got := admit(openNow(t, root), keyOf("turn-a"), intentA); got != repo.TurnReplayed || mode(root) != 0o700 {
			t.Fatal(wrong, got, mode(root))
		}
	}
}

func TestUntrustedDirectoryIsUnavailableAndUntouched(t *testing.T) {
	for _, kind := range []string{"symlink", "dangling", "file", "parent-is-file", "other-owner"} {
		t.Run(kind, func(t *testing.T) {
			base := t.TempDir()
			root, elsewhere := filepath.Join(base, "provider-turns"), filepath.Join(base, "elsewhere")
			key := keyOf("turn-a")
			var err error
			switch kind {
			case "symlink":
				err = errors.Join(os.Mkdir(elsewhere, 0o755), os.WriteFile(fileOf(elsewhere, key), encode(intentA), 0o600), os.Symlink(elsewhere, root))
			case "dangling":
				err = os.Symlink(elsewhere, root)
			case "file":
				err = os.WriteFile(root, nil, 0o600)
			case "parent-is-file":
				err = os.WriteFile(elsewhere, nil, 0o600)
				root = filepath.Join(elsewhere, "provider-turns")
			case "other-owner":
				err = errors.Join(os.Mkdir(root, 0o700), os.WriteFile(fileOf(root, key), encode(intentA), 0o600))
			}
			if err != nil {
				t.Fatal(err)
			}
			store := openNow(t, root)
			if kind == "other-owner" {
				store.user++
			}
			if got := admit(store, key, intentA); got != repo.TurnUnavailable {
				t.Fatal(got)
			}
			if got := release(store, key); got != repo.ReleaseUnavailable {
				t.Fatal(got)
			}
			switch kind {
			case "symlink":
				info, err := os.Stat(elsewhere)
				if err != nil || info.Mode().Perm() != 0o755 || onDisk(t, elsewhere, key) != "complete" {
					t.Fatal("the link target was changed", err)
				}
			case "dangling":
				if _, err := os.Lstat(elsewhere); !errors.Is(err, fs.ErrNotExist) {
					t.Fatal("the link target was created", err)
				}
			case "other-owner":
				if onDisk(t, root, key) != "complete" {
					t.Fatal("a record of an untrusted directory was removed")
				}
			}
		})
	}
}

// A directory that is moved away and replaced during one call must be noticed.
func TestSwappedDirectoryIsNoticed(t *testing.T) {
	key := keyOf("turn-a")
	for _, c := range []struct {
		name, step, call, want string
		link                   bool
		moved, fresh           string
	}{
		{"admit before the create", "directoryOpen", "admit", "unavailable", false, "absent", "absent"},
		{"admit behind a link back", "directoryOpen", "admit", "unavailable", true, "absent", "absent"},
		{"admit while creating", "write", "admit", "unknown", false, "complete", "absent"},
		{"admit after the sync", "directorySynced", "admit", "unknown", false, "complete", "absent"},
		{"release before the unlink", "directoryOpen", "release", "unavailable", false, "complete", "absent"},
		{"release after the unlink", "directorySync", "release", "unknown", false, "absent", "absent"},
		{"admit while waiting for the lock", "lock", "admit", "unavailable", false, "absent", "absent"},
		{"release while waiting for the lock", "lock", "release", "unavailable", false, "complete", "absent"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := records(t)
			moved := root + ".moved"
			store := openNow(t, root)
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			if c.call == "release" && admit(openNow(t, root), key, intentA) != repo.TurnAdmitted {
				t.Fatal("seed")
			}
			swap := func() error {
				if err := os.Rename(root, moved); err != nil {
					t.Fatal(err)
				}
				var err error
				if c.link {
					err = os.Symlink(moved, root)
				} else {
					err = os.Mkdir(root, 0o700)
				}
				if err != nil {
					t.Fatal(err)
				}
				return nil
			}
			if c.step == "directoryOpen" {
				// Swap once the old directory is open, not before it.
				real := store.system.open
				store.system.open = func(path string, flags int, mode uint32) (int, error) {
					fd, err := real(path, flags, mode)
					if failed := swap(); failed != nil {
						return -1, failed
					}
					return fd, err
				}
			} else {
				intercept(store, c.step, swap)
			}
			got := ""
			if c.call == "admit" {
				got = string(admit(store, key, intentA))
			} else {
				got = string(release(store, key))
			}
			if got != c.want {
				t.Fatal(got, "want", c.want)
			}
			if got := onDisk(t, moved, key); got != c.moved {
				t.Fatal("moved directory", got)
			}
			if !c.link {
				if got := onDisk(t, root, key); got != c.fresh {
					t.Fatal("new directory", got)
				}
			}
		})
	}
}
