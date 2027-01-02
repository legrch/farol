//go:build darwin || linux

package registry

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// The steps of one save, as the faulty folder names them.
const (
	stepLook   = "stat"
	stepCreate = "create"
	stepWrite  = "write"
	stepSync   = "file sync"
	stepClose  = "file close"
	stepVerify = "verify"
	stepRename = "rename"
	stepSettle = "directory sync"
	stepRead   = "read"
)

var fault = errors.New("fault")

// faulty is the real folder with something done around one of its steps. before
// may refuse the step; after runs once it is done and may still report failure.
type faulty struct {
	folder
	log    *[]string
	before map[string]func(int) error
	after  map[string]func(int) error
	seen   map[string]int
}

func (f *faulty) step(name string, act func() error) error {
	*f.log = append(*f.log, name)
	f.seen[name]++
	if hook := f.before[name]; hook != nil {
		if err := hook(f.seen[name]); err != nil {
			return err
		}
	}
	err := act()
	if hook := f.after[name]; hook != nil && err == nil {
		err = hook(f.seen[name])
	}
	return err
}

func (f *faulty) stat(name string) (found entry, err error) {
	step := stepLook
	if name != fileName {
		step = "stat temporary"
	}
	err = f.step(step, func() error { found, err = f.folder.stat(name); return err })
	return found, err
}

func (f *faulty) read(name string) (data []byte, err error) {
	err = f.step(stepRead, func() error { data, err = f.folder.read(name); return err })
	return data, err
}

func (f *faulty) create(name string) (created file, err error) {
	err = f.step(stepCreate, func() error { created, err = f.folder.create(name); return err })
	if err != nil {
		return nil, err
	}
	return faultyFile{created, f}, nil
}

func (f *faulty) rename(from, to string) error {
	return f.step(stepRename, func() error { return f.folder.rename(from, to) })
}

func (f *faulty) sync() error { return f.step(stepSettle, f.folder.sync) }

type faultyFile struct {
	file
	f *faulty
}

func (w faultyFile) Write(data []byte) (n int, err error) {
	err = w.f.step(stepWrite, func() error { n, err = w.file.Write(data); return err })
	return n, err
}

func (w faultyFile) Sync() error { return w.f.step(stepSync, w.file.Sync) }

func (w faultyFile) Close() error {
	err := w.f.step(stepClose, w.file.Close)
	if err != nil {
		// The descriptor goes whatever is reported.
		w.file.Close()
	}
	return err
}

type holder struct {
	log    *[]string
	verify func() error
}

func (h holder) Verify() error {
	*h.log = append(*h.log, stepVerify)
	if h.verify != nil {
		return h.verify()
	}
	return nil
}

func inject(r *Repo, log *[]string, before, after map[string]func(int) error) {
	r.open = func(directory string) (folder, error) {
		held, err := openFolder(directory)
		if err != nil {
			return nil, err
		}
		return &faulty{
			folder: held,
			log:    log,
			before: before,
			after:  after,
			seen:   map[string]int{},
		}, nil
	}
}

func state(revision uint64) conversation.Stored {
	return conversation.Stored{
		Revision: revision,
		Tasks: []conversation.Tab{
			{
				ID:        "a",
				SessionID: "a",
				TurnID:    "a",
				Label:     "Task " + strconv.FormatUint(revision, 10),
				Lifecycle: conversation.Running,
			},
		},
	}
}

func written(t *testing.T, revision uint64) []byte {
	t.Helper()
	data, err := encode(state(revision), stored)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// names are the entries of the directory.
func names(t *testing.T, target string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(target))
	if err != nil {
		t.Fatal(err)
	}
	found := []string{}
	for _, each := range entries {
		found = append(found, each.Name())
	}
	return found
}

type answer int

const (
	saved answer = iota
	notSaved
	unsure
)

func check(t *testing.T, err error, want answer) {
	t.Helper()
	got := saved
	switch {
	case errors.Is(err, repoport.ErrRegistryUnsaved) && errors.Is(err, repoport.ErrRegistryUnknown):
		t.Fatal("both answers", err)
	case errors.Is(err, repoport.ErrRegistryUnsaved):
		got = notSaved
	case errors.Is(err, repoport.ErrRegistryUnknown):
		got = unsure
	case err != nil:
		t.Fatal("an unclassified answer", err)
	}
	if got != want {
		t.Fatalf("answer %d, want %d: %v", got, want, err)
	}
}

func always(int) error { return fault }

func once(n int) error {
	if n == 1 {
		return fault
	}
	return nil
}

// A fault at every step, the answer and the bytes left behind.
func TestASaveUnderFaults(t *testing.T) {
	const (
		old    = "old"
		next   = "new"
		other  = "other"
		absent = "absent"
	)
	replace := func(target string, then error) func(int) error {
		return func(int) error {
			// Another private file, renamed into the place as a writer would.
			if err := os.WriteFile(target+".other", []byte(other), 0o600); err != nil {
				return err
			}
			if err := os.Rename(target+".other", target); err != nil {
				return err
			}
			return then
		}
	}
	type hooks = map[string]func(int) error
	for _, c := range []struct {
		name   string
		empty  bool
		before func(target string) hooks
		after  func(target string) hooks
		verify error
		want   answer
		disk   string
	}{
		{name: "no fault", want: saved, disk: next},
		{name: "no fault, first save", empty: true, want: saved, disk: next},
		{
			name:   "look at the target",
			before: func(string) hooks { return hooks{stepLook: always} },
			want:   notSaved,
			disk:   old,
		},
		{name: "create", before: func(string) hooks { return hooks{stepCreate: always} }, want: notSaved, disk: old},
		{name: "write", before: func(string) hooks { return hooks{stepWrite: always} }, want: notSaved, disk: old},
		{name: "file sync", before: func(string) hooks { return hooks{stepSync: always} }, want: notSaved, disk: old},
		{name: "file close", after: func(string) hooks { return hooks{stepClose: always} }, want: notSaved, disk: old},
		{
			name:   "look at the temporary",
			before: func(string) hooks { return hooks{"stat temporary": always} },
			want:   notSaved,
			disk:   old,
		},
		{name: "the hold is lost", verify: clientport.ErrLeaseLost, want: notSaved, disk: old},
		{name: "rename fails", before: func(string) hooks { return hooks{stepRename: always} }, want: notSaved, disk: old},
		{
			name:   "rename fails, first save",
			empty:  true,
			before: func(string) hooks { return hooks{stepRename: always} },
			want:   notSaved,
			disk:   absent,
		},
		{
			name:  "rename done, reported failed",
			after: func(string) hooks { return hooks{stepRename: always} },
			want:  saved,
			disk:  next,
		},
		{
			name:  "first rename done, reported failed",
			empty: true,
			after: func(string) hooks { return hooks{stepRename: always} },
			want:  saved,
			disk:  next,
		},
		{
			name:   "rename done, reported failed, and the sync fails",
			after:  func(string) hooks { return hooks{stepRename: always} },
			before: func(string) hooks { return hooks{stepSettle: always} },
			want:   unsure,
			disk:   next,
		},
		{
			name:   "directory sync fails once",
			before: func(string) hooks { return hooks{stepSettle: once} },
			want:   saved,
			disk:   next,
		},
		{
			name:   "directory sync fails twice",
			before: func(string) hooks { return hooks{stepSettle: always} },
			want:   unsure,
			disk:   next,
		},
		{
			name: "directory sync fails and the new file cannot be read",
			before: func(string) hooks {
				return hooks{
					stepSettle: once,
					stepRead:   always,
				}
			},
			want: unsure,
			disk: next,
		},
		{
			name:   "rename fails and somebody else took the target",
			before: func(target string) hooks { return hooks{stepRename: replace(target, fault)} },
			want:   unsure,
			disk:   other,
		},
		{
			name: "rename done, somebody else took the target, and the sync fails",
			after: func(target string) hooks {
				return hooks{stepRename: replace(target, nil)}
			},
			before: func(string) hooks { return hooks{stepSettle: once} },
			want:   unsure,
			disk:   other,
		},
		{
			name: "rename done, the old file is back, and the sync fails",
			after: func(target string) hooks {
				return hooks{stepRename: func(int) error { return os.Rename(target+".kept", target) }}
			},
			before: func(target string) hooks {
				return hooks{
					stepRename: func(int) error { return os.Link(target, target+".kept") },
					stepSettle: once,
				}
			},
			want: unsure,
			disk: old,
		},
		{
			name: "rename fails and the target is gone",
			before: func(target string) hooks {
				return hooks{stepRename: func(int) error { return errors.Join(fault, os.Remove(target)) }}
			},
			want: unsure,
			disk: absent,
		},
		{
			name: "rename fails and the target was rewritten in place",
			before: func(target string) hooks {
				return hooks{stepRename: func(int) error { return errors.Join(fault, os.WriteFile(target, []byte(other), 0o600)) }}
			},
			want: unsure,
			disk: other,
		},
		{
			name: "rename fails and the target cannot be looked at",
			before: func(string) hooks {
				return hooks{
					stepRename: always,
					stepLook: func(n int) error {
						if n > 1 {
							return fault
						}
						return nil
					},
				}
			},
			want: unsure,
			disk: old,
		},
		{
			// Our file left its temporary name: it may have been the target.
			name: "rename fails and the temporary is gone",
			before: func(target string) hooks {
				return hooks{stepRename: func(int) error {
					temporaries, _ := filepath.Glob(filepath.Join(filepath.Dir(target), ".*.tmp"))
					return errors.Join(fault, os.Remove(temporaries[0]))
				}}
			},
			want: unsure,
			disk: old,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, target := profile(t)
			if !c.empty {
				if err := save(r, background, state(1), stored, nil); err != nil {
					t.Fatal(err)
				}
			}
			var log []string
			var before, after hooks
			if c.before != nil {
				before = c.before(target)
			}
			if c.after != nil {
				after = c.after(target)
			}
			inject(r, &log, before, after)
			err := save(r, background, state(2), stored, holder{&log, func() error { return c.verify }})
			check(t, err, c.want)
			if c.verify != nil && !errors.Is(err, c.verify) {
				t.Fatal("the cause is lost", err)
			}
			switch c.disk {
			case absent:
				if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
			default:
				want := map[string][]byte{
					old:   written(t, 1),
					next:  written(t, 2),
					other: []byte(other),
				}[c.disk]
				if got := content(t, target); !bytes.Equal(got, want) {
					t.Fatalf("on disk\n%q\nwant %s", got, c.disk)
				}
			}
			for _, name := range names(t, target) {
				if strings.HasSuffix(name, ".tmp") {
					t.Fatal("a temporary file stayed", name)
				}
			}
		})
	}
}

// The hold is verified once, after the whole temporary file is durable and
// directly before it takes the target's place.
func TestTheHoldIsVerifiedDirectlyBeforeTheRename(t *testing.T) {
	r, target := profile(t)
	if err := save(r, background, state(1), stored, nil); err != nil {
		t.Fatal(err)
	}
	var log []string
	inject(r, &log, nil, nil)
	verify := func() error {
		temporaries, _ := filepath.Glob(filepath.Join(filepath.Dir(target), ".live-tasks.json.*.tmp"))
		if len(temporaries) != 1 || !bytes.Equal(content(t, temporaries[0]), written(t, 2)) {
			t.Error("the new state is not written yet", temporaries)
		}
		if !bytes.Equal(content(t, target), written(t, 1)) {
			t.Error("the target already changed")
		}
		if info, err := os.Stat(temporaries[0]); err != nil || info.Mode() != 0o600 {
			t.Error(info.Mode(), err)
		}
		return nil
	}
	if err := save(r, background, state(2), stored, holder{&log, verify}); err != nil {
		t.Fatal(err)
	}
	want := []string{stepLook, stepCreate, stepWrite, stepSync, stepClose, "stat temporary", stepVerify, stepRename, stepSettle}
	if !slices.Equal(log, want) {
		t.Fatal(log)
	}
}

func TestASaveNeverStartedIsNotSaved(t *testing.T) {
	r, target := profile(t)
	if err := save(r, background, state(1), stored, nil); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(background)
	var log []string
	inject(r, &log, map[string]func(int) error{stepSync: func(int) error { cancel(); return nil }}, nil)
	err := save(r, cancelled, state(2), stored, nil)
	check(t, err, notSaved)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	log = nil
	check(t, save(r, cancelled, state(2), stored, nil), notSaved)
	if len(log) != 0 {
		t.Fatal("a cancelled save touched the folder", log)
	}
	refused := state(2)
	refused.Tasks[0].Label = ""
	err = save(r, background, refused, stored, nil)
	check(t, err, notSaved)
	if !errors.Is(err, domain.ErrConversationValue) {
		t.Fatal(err)
	}
	r.open = func(string) (folder, error) { return nil, repoport.ErrRegistryUnsafe }
	check(t, save(r, background, state(2), stored, nil), notSaved)
	if !bytes.Equal(content(t, target), written(t, 1)) || len(names(t, target)) != 1 {
		t.Fatal(names(t, target))
	}
}

// What stands in the file's place and is not a private file is left alone.
func TestASaveRefusesAnUnsafeTarget(t *testing.T) {
	for name, spoil := range spoilers {
		t.Run(name, func(t *testing.T) {
			r, target := profile(t)
			if err := save(r, background, state(1), stored, nil); err != nil {
				t.Fatal(err)
			}
			spoil(t, target)
			before, err := os.Lstat(target)
			if err != nil {
				t.Fatal(err)
			}
			err = save(r, background, state(2), stored, nil)
			check(t, err, notSaved)
			if !errors.Is(err, repoport.ErrRegistryUnsafe) {
				t.Fatal(err)
			}
			if after, err := os.Lstat(target); err != nil || !os.SameFile(before, after) || after.Mode() != before.Mode() {
				t.Fatal("the target changed", err)
			}
		})
	}
}

func TestConcurrentSavesLeaveOneWholeState(t *testing.T) {
	r, target := profile(t)
	held := own(t, r)
	var saves sync.WaitGroup
	for i := range 8 {
		saves.Go(func() {
			if err := held.SaveRegistry(background, repoport.SaveRegistryParams{
				State: state(uint64(i)),
				At:    stored,
				Hold:  nil,
			}); err != nil {
				t.Error(err)
			}
		})
	}
	saves.Wait()
	loadedPtr, err := held.FindRegistry(background)
	found := loadedPtr != nil
	var loaded conversation.Stored
	if loadedPtr != nil {
		loaded = *loadedPtr
	}
	if err != nil || !found || !bytes.Equal(content(t, target), written(t, loaded.Revision)) || len(names(t, target)) != 1 {
		t.Fatal(found, err, names(t, target))
	}
}

func TestTheTemporaryNameIsTheStoresName(t *testing.T) {
	first, err := temporaryName()
	if err != nil {
		t.Fatal(err)
	}
	second, _ := temporaryName()
	const shape = `.live-tasks.json.xxxxxxxx-xxxx-4xxx-xxxx-xxxxxxxxxxxx.tmp`
	if first == second || len(first) != len(shape) {
		t.Fatal(first, second)
	}
	for i, want := range []byte(shape) {
		if want != 'x' && first[i] != want || want == 'x' && !strings.ContainsRune("0123456789abcdef-", rune(first[i])) {
			t.Fatal(first)
		}
	}
}

const (
	killDirectory = "FAROL_TEST_KILL_DIRECTORY"
	killPoint     = "FAROL_TEST_KILL_POINT"
)

// TestSaveUntilKilled is the process the next test kills. It does nothing on its
// own.
func TestSaveUntilKilled(t *testing.T) {
	directory, point := os.Getenv(killDirectory), os.Getenv(killPoint)
	if directory == "" {
		return
	}
	r, err := New(directory)
	if err != nil {
		t.Fatal(err)
	}
	die := map[string]func(int) error{}
	when, step, _ := strings.Cut(point, " ")
	die[step] = func(int) error {
		syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {}
	}
	var log []string
	before, after := die, map[string]func(int) error(nil)
	if when == "after" {
		before, after = nil, die
	}
	inject(r, &log, before, after)
	t.Fatal("survived", save(r, background, state(2), stored, holder{log: &log}))
}

// A process killed at any step leaves the old file or the new one, whole. A
// temporary file it leaves changes no later load or save and is never removed:
// the TypeScript store does not sweep them either.
func TestAKilledSaveLeavesOneWholeFile(t *testing.T) {
	for _, step := range []string{stepCreate, stepWrite, stepSync, stepClose, stepRename, stepSettle} {
		for _, when := range []string{"before", "after"} {
			t.Run(when+" "+step, func(t *testing.T) {
				r, target := profile(t)
				if err := save(r, background, state(1), stored, nil); err != nil {
					t.Fatal(err)
				}
				child := exec.Command(os.Args[0], "-test.run=^TestSaveUntilKilled$")
				child.Env = append(os.Environ(), killDirectory+"="+filepath.Dir(filepath.Dir(target)), killPoint+"="+when+" "+step)
				output, err := child.CombinedOutput()
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
					t.Fatalf("%v\n%s", err, output)
				}
				revision := uint64(1)
				if step == stepSettle || step == stepRename && when == "after" {
					revision = 2
				}
				if got := content(t, target); !bytes.Equal(got, written(t, revision)) {
					t.Fatalf("on disk\n%q", got)
				}
				strays := names(t, target)
				stray := revision == 1 && !(step == stepCreate && when == "before")
				if (len(strays) == 2) != stray {
					t.Fatal(strays)
				}
				loaded, found, err := load(r, background)
				if err != nil || !found || loaded.Revision != revision {
					t.Fatal(found, loaded, err)
				}
				if err := save(r, background, state(3), stored, nil); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(names(t, target), strays) || !bytes.Equal(content(t, target), written(t, 3)) {
					t.Fatal(names(t, target))
				}
			})
		}
	}
}

// The directory is judged again directly before the rename, after the lease.
func TestADirectoryMovedDuringASaveRefusesIt(t *testing.T) {
	r, target := profile(t)
	held := own(t, r)
	must(t, held.SaveRegistry(background, repoport.SaveRegistryParams{
		State: state(1),
		At:    stored,
		Hold:  nil,
	}))
	directory := filepath.Dir(target)
	var log []string
	err := held.SaveRegistry(background, repoport.SaveRegistryParams{
		State: state(2),
		At:    stored,
		Hold:  holder{&log, func() error { return os.Rename(directory, directory+".moved") }},
	})
	check(t, err, notSaved)
	if !errors.Is(err, repoport.ErrRegistryUnreadable) {
		t.Fatal(err)
	}
	if got := content(t, filepath.Join(directory+".moved", fileName)); !bytes.Equal(got, written(t, 1)) {
		t.Fatalf("%s", got)
	}
}

func TestClosingWaitsForTheRunningSave(t *testing.T) {
	r, target := profile(t)
	held := own(t, r)
	saving, finish := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(finish) })
	// Before the cleanup that closes the owner, which waits for the save.
	t.Cleanup(release)
	var log []string
	done := make(chan error, 1)
	go func() {
		done <- held.SaveRegistry(background, repoport.SaveRegistryParams{
			State: state(1),
			At:    stored,
			Hold: holder{&log, func() error {
				close(saving)
				<-finish
				return nil
			}},
		})
	}()
	<-saving
	closed := make(chan error, 1)
	go func() { closed <- held.Close() }()
	select {
	case <-closed:
		t.Fatal("given up during a save")
	case <-time.After(100 * time.Millisecond):
	}
	// Nobody else gets the directory meanwhile.
	other, err := New(filepath.Dir(filepath.Dir(target)))
	must(t, err)
	if ownResult, err := other.OwnRegistry(background); err != nil || !ownResult.Busy {
		t.Fatal(ownResult, err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	must(t, <-closed)
}
