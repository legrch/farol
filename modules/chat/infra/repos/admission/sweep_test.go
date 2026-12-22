//go:build darwin || linux

package admission

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
)

func written(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestSweepAtTheSharedRetentionEdge(t *testing.T) {
	fixture := shared(t)
	if retention.Milliseconds() != fixture.Retention.Milliseconds {
		t.Fatal(retention)
	}
	for _, c := range fixture.Retention.Cases {
		t.Run(c.Name, func(t *testing.T) {
			root := records(t)
			key := keyOf("turn-aged")
			if admit(openAt(t, root, present), key, intentA) != repo.TurnAdmitted {
				t.Fatal("seed")
			}
			written(t, fileOf(root, key), present.Add(-time.Duration(c.AgeMilliseconds)*time.Millisecond))
			// The repeat itself sweeps first: past the window it is admitted as new.
			want := map[string]repo.TurnAdmission{"kept": repo.TurnReplayed, "removed": repo.TurnAdmitted}[c.Expect]
			if got := admit(openAt(t, root, present), key, intentA); want == "" || got != want {
				t.Fatal(got, c.Expect)
			}
		})
	}
}

func TestSweepRunsOnceAndRemovesOnlyOldRegularRecords(t *testing.T) {
	root := records(t)
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	old := present.Add(-retention - time.Second)
	foreign := []string{"notes.txt", strings.Repeat("A", 64) + ".json", "a.json", keyOf("tmp") + ".json.tmp"}
	for _, name := range foreign {
		if err := os.WriteFile(filepath.Join(root, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		written(t, filepath.Join(root, name), old)
	}
	directory, pipe, link, aged := keyOf("directory"), keyOf("pipe"), keyOf("link"), keyOf("aged")
	target := filepath.Join(filepath.Dir(root), "target")
	if err := errors.Join(
		os.Mkdir(fileOf(root, directory), 0o700),
		syscall.Mkfifo(fileOf(root, pipe), 0o600),
		os.WriteFile(target, nil, 0o600),
		os.Symlink(target, fileOf(root, link)),
		os.WriteFile(fileOf(root, aged), nil, 0o600),
	); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{fileOf(root, directory), fileOf(root, pipe), target, fileOf(root, aged)} {
		written(t, path, old)
	}
	store := openAt(t, root, present)
	// Release does not sweep.
	if release(store, keyOf("none")) != repo.TurnReleased || onDisk(t, root, aged) != "empty" {
		t.Fatal("release swept")
	}
	if admit(store, keyOf("first"), intentA) != repo.TurnAdmitted {
		t.Fatal("first")
	}
	if onDisk(t, root, aged) != "absent" {
		t.Fatal("old record kept")
	}
	for _, name := range append(foreign, directory+".json", pipe+".json", link+".json") {
		if _, err := os.Lstat(filepath.Join(root, name)); err != nil {
			t.Fatal("removed", name, err)
		}
	}
	// Once per repository: what ages afterwards waits for the next one.
	written(t, fileOf(root, keyOf("first")), old)
	if got := admit(store, keyOf("first"), intentA); got != repo.TurnReplayed {
		t.Fatal(got)
	}
	if got := admit(openAt(t, root, present), keyOf("first"), intentA); got != repo.TurnAdmitted {
		t.Fatal(got)
	}
}

func TestSweepWaitsForTheFirstUsableDirectory(t *testing.T) {
	root := records(t)
	key := keyOf("aged")
	if admit(openAt(t, root, present), key, intentA) != repo.TurnAdmitted {
		t.Fatal("seed")
	}
	written(t, fileOf(root, key), present.Add(-retention-time.Second))
	store := openAt(t, root, present)
	real := store.system
	intercept(store, "directoryOpen", failing)
	if admit(store, keyOf("first"), intentA) != repo.TurnUnavailable || onDisk(t, root, key) != "complete" {
		t.Fatal("swept without a directory")
	}
	store.system = real
	if admit(store, keyOf("first"), intentA) != repo.TurnAdmitted || onDisk(t, root, key) != "absent" {
		t.Fatal("the sweep was spent on a failed open")
	}
}

func TestSweepFailureNeverBlocksAnAdmission(t *testing.T) {
	root := records(t)
	key := keyOf("aged")
	if admit(openAt(t, root, present), key, intentA) != repo.TurnAdmitted {
		t.Fatal("seed")
	}
	written(t, fileOf(root, key), present.Add(-retention-time.Second))
	store := openAt(t, root, present)
	intercept(store, "unlink", failing)
	if got := admit(store, keyOf("first"), intentA); got != repo.TurnAdmitted || onDisk(t, root, key) != "complete" {
		t.Fatal(got)
	}
}

// The clock is far ahead, so the sweep would take a record written now. No
// admission of the same repository may create one before the sweep has ended.
func TestSweepNeverRemovesARecordJustCreated(t *testing.T) {
	root := records(t)
	decoy := keyOf("decoy")
	if admit(openAt(t, root, time.Now()), decoy, intentA) != repo.TurnAdmitted {
		t.Fatal("seed")
	}
	store := openAt(t, root, time.Now().Add(2*retention))
	real := store.system.unlinkat
	sweeping, proceed := make(chan struct{}), make(chan struct{})
	store.system.unlinkat = func(directory int, name string, flags int) error {
		close(sweeping)
		<-proceed
		return real(directory, name, flags)
	}
	first, second := make(chan repo.TurnAdmission, 1), make(chan repo.TurnAdmission, 1)
	go func() { first <- admit(store, keyOf("first"), intentA) }()
	<-sweeping
	go func() { second <- admit(store, keyOf("second"), intentA) }()
	select {
	case got := <-second:
		t.Error("admitted during the sweep", got)
		second <- got
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := os.Lstat(fileOf(root, keyOf("second"))); !errors.Is(err, fs.ErrNotExist) {
		t.Error("created during the sweep", err)
	}
	close(proceed)
	if <-first != repo.TurnAdmitted || <-second != repo.TurnAdmitted {
		t.Fatal("not admitted")
	}
	for _, name := range []string{"first", "second"} {
		if onDisk(t, root, keyOf(name)) != "complete" {
			t.Fatal("lost", name)
		}
	}
}
