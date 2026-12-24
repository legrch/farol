//go:build darwin || linux

package fence

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func record(id string) domain.Record {
	return domain.Record{Operation: domain.Operation{ID: id, Task: "task"}, RaisedAt: "2026-12-01T10:00:00.000Z"}
}

// The bytes are what the TypeScript writes for the same record.
func TestARecordIsWrittenAsTheTypeScriptWritesIt(t *testing.T) {
	repo := fixture(t)
	if err := os.Mkdir(repo.directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := repo.Write(record("a</>\u2028")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo.directory, domain.Name("a</>\u2028"))
	raw, err := os.ReadFile(path)
	want := "{\"schema\":1,\"kind\":\"summary_only_phase\",\"operationId\":\"a</>\u2028\",\"taskId\":\"task\",\"raisedAt\":\"2026-12-01T10:00:00.000Z\"}"
	if err != nil || string(raw) != want {
		t.Fatalf("%q %v", raw, err)
	}
	read, entry := repo.Inspect(domain.Name("a</>\u2028"))
	if entry != domain.Raised || read != record("a</>\u2028") {
		t.Fatal(read, entry)
	}
	if _, entry := repo.Inspect("absent"); entry != domain.Gone {
		t.Fatal(entry)
	}
}

func TestARecordThatMayHaveLandedIsUnknown(t *testing.T) {
	refused := errors.New("sync refused")
	for _, step := range []struct {
		name  string
		fail  int
		kind  failure.Kind
		entry domain.Entry
	}{
		// Before the rename nothing fences; from the rename on it may.
		{"temporary", 1, failure.Refused, domain.Gone},
		{"directory", 2, failure.Unknown, domain.Raised},
	} {
		repo := fixture(t)
		if err := os.Mkdir(repo.directory, 0o700); err != nil {
			t.Fatal(err)
		}
		syncs := 0
		repo.sync = func(fd int) error {
			if syncs++; syncs == step.fail {
				return refused
			}
			return unix.Fsync(fd)
		}
		err := domain.Refused(repo.Write(record("op")))
		if !errors.Is(err, refused) || failure.Of(err) != step.kind {
			t.Fatal(step.name, err, failure.Of(err))
		}
		if _, entry := repo.Inspect(domain.Name("op")); entry != step.entry {
			t.Fatal(step.name, entry)
		}
	}
	repo := fixture(t)
	if err := os.MkdirAll(filepath.Join(repo.directory, domain.Name("op")), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := repo.Write(record("op")); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	temporary := domain.Name("op") + "." + strconv.Itoa(os.Getpid()) + ".tmp"
	if found, _ := repo.Exists(temporary); found {
		t.Fatal("temporary of a failed rename stayed")
	}
}

func TestAMarkerThatWasMadeButNotSyncedIsUnknown(t *testing.T) {
	repo := fixture(t)
	if err := repo.Reserve("m", "op"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.Mkdir(repo.directory, 0o700); err != nil {
		t.Fatal(err)
	}
	refused := errors.New("sync refused")
	repo.sync = func(int) error { return refused }
	if err := repo.Reserve("m", "op"); !errors.Is(err, refused) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(repo.directory, "m"))
	if err != nil || string(raw) != `{"schema":1,"operationId":"op"}` {
		t.Fatalf("%q %v", raw, err)
	}
	if err := repo.Reserve("m", "op"); !errors.Is(err, fs.ErrExist) {
		t.Fatal(err)
	}
}

func TestLoadFollowsALinkAndInspectDoesNot(t *testing.T) {
	repo := fixture(t)
	if err := os.Mkdir(repo.directory, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := encode(record("op"))
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(repo.root, "elsewhere"), string(raw), 0o600)
	if err := os.Symlink("../elsewhere", filepath.Join(repo.directory, "link")); err != nil {
		t.Fatal(err)
	}
	if _, entry := repo.Inspect("link"); entry != domain.Unreadable {
		t.Fatal(entry)
	}
	if got, ok := repo.Load("link"); !ok || got != record("op") {
		t.Fatal(got, ok)
	}
	if err := unix.Mkfifo(filepath.Join(repo.directory, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := repo.Load("pipe"); ok {
		t.Fatal("read a pipe")
	}
	if _, entry := repo.Inspect("pipe"); entry != domain.Unreadable {
		t.Fatal(entry)
	}
}
