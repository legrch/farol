//go:build darwin || linux

package fence

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func record(id string) fence.Record {
	return fence.Record{
		Operation: fence.Operation{
			ID:   id,
			Task: "task",
		},
		RaisedAt: "2026-12-01T10:00:00.000Z",
	}
}

// The bytes are what the TypeScript writes for the same record.
func TestARecordIsWrittenAsTheTypeScriptWritesIt(t *testing.T) {
	repo := fixture(t)
	if err := os.Mkdir(repo.directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := repo.WriteRecord(record("a</>\u2028")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo.directory, fence.Name("a</>\u2028"))
	raw, err := os.ReadFile(path)
	want := "{\"schema\":1,\"kind\":\"summary_only_phase\",\"operationId\":\"a</>\u2028\",\"taskId\":\"task\",\"raisedAt\":\"2026-12-01T10:00:00.000Z\"}"
	if err != nil || string(raw) != want {
		t.Fatalf("%q %v", raw, err)
	}
	inspection := repo.InspectEntry(fence.Name("a</>\u2028"))
	if inspection.Entry != fence.Raised || inspection.Record != record("a</>\u2028") {
		t.Fatal(inspection.Record, inspection.Entry)
	}
	if inspection := repo.InspectEntry("absent"); inspection.Entry != fence.Gone {
		t.Fatal(inspection.Entry)
	}
}

func TestARecordThatMayHaveLandedIsUnknown(t *testing.T) {
	refused := errors.New("sync refused")
	for _, step := range []struct {
		name  string
		fail  int
		kind  failure.Kind
		entry fence.Entry
	}{
		// Before the rename nothing fences; from the rename on it may.
		{"temporary", 1, failure.Refused, fence.Gone},
		{"directory", 2, failure.Unknown, fence.Raised},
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
		err := fence.Refused(repo.WriteRecord(record("op")))
		if !errors.Is(err, refused) || failure.Of(err) != step.kind {
			t.Fatal(step.name, err, failure.Of(err))
		}
		if inspection := repo.InspectEntry(fence.Name("op")); inspection.Entry != step.entry {
			t.Fatal(step.name, inspection.Entry)
		}
	}
	repo := fixture(t)
	if err := os.MkdirAll(filepath.Join(repo.directory, fence.Name("op")), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := repo.WriteRecord(record("op")); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	temporary := fence.Name("op") + "." + strconv.Itoa(os.Getpid()) + ".tmp"
	if found, _ := repo.HasEntry(temporary); found {
		t.Fatal("temporary of a failed rename stayed")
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
	if inspection := repo.InspectEntry("link"); inspection.Entry != fence.Unreadable {
		t.Fatal(inspection.Entry)
	}
	if loaded := repo.LoadRecord("link"); loaded == nil || *loaded != record("op") {
		t.Fatal(loaded)
	}
	if err := unix.Mkfifo(filepath.Join(repo.directory, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if record := repo.LoadRecord("pipe"); record != nil {
		t.Fatal("read a pipe")
	}
	if inspection := repo.InspectEntry("pipe"); inspection.Entry != fence.Unreadable {
		t.Fatal(inspection.Entry)
	}
}
