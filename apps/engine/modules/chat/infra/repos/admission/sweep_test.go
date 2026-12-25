//go:build darwin || linux

package admission

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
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
	// Every file that a sweep here may see has its time set by the test.
	fixed := time.Unix(1_800_000_000, 0)
	for _, c := range fixture.Retention.Cases {
		t.Run(c.Name, func(t *testing.T) {
			root := records(t)
			key := keyOf("turn-aged")
			if admit(openAt(t, root, fixed), key, intentA) != repo.TurnAdmitted {
				t.Fatal("seed")
			}
			written(t, fileOf(root, key), fixed.Add(-time.Duration(c.AgeMilliseconds)*time.Millisecond))
			// The repeat itself sweeps first: past the window it is admitted as new.
			want := map[string]repo.TurnAdmission{"kept": repo.TurnReplayed, "removed": repo.TurnAdmitted}[c.Expect]
			if got := admit(openAt(t, root, fixed), key, intentA); want == "" || got != want {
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
	old := past()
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
	store := openNow(t, root)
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
	if got := admit(openNow(t, root), keyOf("first"), intentA); got != repo.TurnAdmitted {
		t.Fatal(got)
	}
}

func TestSweepWaitsForTheFirstUsableDirectory(t *testing.T) {
	root := records(t)
	key := keyOf("aged")
	if admit(openNow(t, root), key, intentA) != repo.TurnAdmitted {
		t.Fatal("seed")
	}
	written(t, fileOf(root, key), past())
	store := openNow(t, root)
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
	if admit(openNow(t, root), key, intentA) != repo.TurnAdmitted {
		t.Fatal("seed")
	}
	written(t, fileOf(root, key), past())
	store := openNow(t, root)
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
	if admit(openNow(t, root), decoy, intentA) != repo.TurnAdmitted {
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

// One repository is paused between the stat and the unlink of an expired record.
// Without the lock another one would remove that record, admit its turn, and then
// lose the new record to the pending unlink and have it admitted a second time.
func TestSweepOfOneRepositoryNeverRemovesTheAdmissionOfAnother(t *testing.T) {
	root := records(t)
	key := keyOf("turn-a")
	if admit(openNow(t, root), key, intentA) != repo.TurnAdmitted {
		t.Fatal("seed")
	}
	written(t, fileOf(root, key), past())
	first, second := openNow(t, root), openNow(t, root)
	unlinkat := first.system.unlinkat
	sweeping, proceed := make(chan struct{}), make(chan struct{})
	first.system.unlinkat = func(directory int, name string, flags int) error {
		close(sweeping)
		<-proceed
		return unlinkat(directory, name, flags)
	}
	answers := [2]chan repo.TurnAdmission{make(chan repo.TurnAdmission, 1), make(chan repo.TurnAdmission, 1)}
	go func() { answers[0] <- admit(first, key, intentA) }()
	<-sweeping
	go func() { answers[1] <- admit(second, key, intentA) }()
	select {
	case got := <-answers[1]:
		t.Error("answered during the sweep of another repository", got)
		answers[1] <- got
	case <-time.After(300 * time.Millisecond):
	}
	close(proceed)
	exactlyOne(t, 0, []repo.TurnAdmission{<-answers[0], <-answers[1]})
	if onDisk(t, root, key) != "complete" {
		t.Fatal("the record did not survive")
	}
}

func TestSweepOfAnotherProcessNeverRemovesAnAdmission(t *testing.T) {
	root := records(t)
	key := keyOf("turn-a")
	if admit(openNow(t, root), key, intentA) != repo.TurnAdmitted {
		t.Fatal("seed")
	}
	written(t, fileOf(root, key), past())
	command := childCommand(root, "paused", "")
	proceed, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })
	lines := bufio.NewReader(output)
	if line, err := lines.ReadString('\n'); err != nil || line != "paused\n" {
		t.Fatal(line, err)
	}
	store := openNow(t, root)
	here := make(chan repo.TurnAdmission, 1)
	go func() { here <- admit(store, key, intentA) }()
	select {
	case got := <-here:
		t.Error("answered during the sweep of another process", got)
		here <- got
	case <-time.After(300 * time.Millisecond):
	}
	if err := proceed.Close(); err != nil {
		t.Fatal(err)
	}
	line, err := lines.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Fatal(err)
	}
	exactlyOne(t, 0, []repo.TurnAdmission{repo.TurnAdmission(strings.TrimSpace(line)), <-here})
	if onDisk(t, root, key) != "complete" {
		t.Fatal("the record did not survive")
	}
}
