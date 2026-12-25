//go:build darwin || linux

package mutation

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"golang.org/x/sys/unix"
)

const leftoverSuffix = ".tmp-0011223344556677"

// killedStore is a store whose writer is gone: one admitted operation whose
// outcome was never published, under the key a leftover of it carries.
type killedStore struct {
	root      Root
	selection SettledSelection
	prepared  *domain.State
	key       string
	raw       []byte
}

// installedStore is an empty journal whose Computer root lies under the given
// directories of a private parent. The product's is state/go-core/computer.
func installedStore(t *testing.T, names ...string) Root {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range append(names, "mutations") {
		path = filepath.Join(path, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	path = filepath.Dir(path)
	write(t, filepath.Join(path, writerName), nil, 0600)
	var found unix.Stat_t
	if err := unix.Lstat(path, &found); err != nil {
		t.Fatal(err)
	}
	return Root{Path: path, Device: uint64(found.Dev), Inode: found.Ino, OwnerUID: found.Uid}
}

func killed(t *testing.T) *killedStore {
	t.Helper()
	_, _, prepared := connectorV3Fixture(t)
	root := installedStore(t, "state", "go-core", "computer")
	raw, err := encode(prepared)
	if err != nil {
		t.Fatal(err)
	}
	key, err := recordKey(prepared.Binding().Identity)
	if err != nil {
		t.Fatal(err)
	}
	id := prepared.Binding().Identity
	return &killedStore{root: root, selection: SettledSelection{OwnerID: id.OwnerID, ProfileID: id.ProfileID, ComputerID: id.ComputerID}, prepared: prepared, key: key, raw: raw}
}

func (s *killedStore) journal(name string) string {
	return filepath.Join(s.root.Path, "mutations", name)
}

// state is the desktop's state directory, two above the Computer root.
func (s *killedStore) state() string { return filepath.Dir(filepath.Dir(s.root.Path)) }
func (s *killedStore) directory() string {
	return filepath.Join(s.state(), asideName)
}
func (s *killedStore) aside(name string) string {
	return filepath.Join(s.directory(), name)
}
func (s *killedStore) stage() string { return "." + s.key + leftoverSuffix }

func (s *killedStore) publish(t *testing.T) {
	t.Helper()
	write(t, s.journal(s.key), s.raw, 0600)
}

// freshStart is the next engine: it takes the writer lock and reads the
// history a fresh session starts over.
func (s *killedStore) freshStart(t *testing.T) (*Repository, error) {
	t.Helper()
	r, err := New(context.Background(), s.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	_, err = r.FreshHistory(context.Background(), true, s.selection)
	return r, err
}

func (s *killedStore) starts(t *testing.T) *Repository {
	t.Helper()
	r, err := s.freshStart(t)
	if err != nil {
		t.Fatalf("the fresh start refused: %v", err)
	}
	return r
}

// refusesUnmoved requires the fresh start to refuse as it did over any stage
// file, with every entry of the root exactly where and as it was.
func (s *killedStore) refusesUnmoved(t *testing.T) {
	t.Helper()
	before := settledNativeSnapshot(t, s.root.Path)
	r, err := s.freshStart(t)
	if err == nil || !strings.HasPrefix(err.Error(), "FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED\nCOMPUTER_MUTATION_STORE_") {
		t.Fatalf("the fresh start did not refuse: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	settledNativePreserved(t, s.root.Path, before)
}

// unrepeated requires the operation to be observed only: it is never admitted
// again, so nothing executes it a second time.
func (s *killedStore) unrepeated(t *testing.T, r *Repository) {
	t.Helper()
	admission, err := r.Admit(context.Background(), s.prepared)
	if err != nil || admission.Status != "existing" || admission.Record.Phase() != domain.Prepared {
		t.Fatalf("the operation was admitted again: %+v %v", admission, err)
	}
}

func entries(t *testing.T, directory string) []string {
	t.Helper()
	found, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(found))
	for _, entry := range found {
		names = append(names, entry.Name())
	}
	return names
}

func holds(t *testing.T, path, want string) {
	t.Helper()
	var found unix.Stat_t
	if err := unix.Lstat(path, &found); err != nil || found.Nlink != 1 || uint32(found.Mode)&07777 != 0600 {
		t.Fatalf("%s: %v, links %d, mode %o", filepath.Base(path), err, found.Nlink, found.Mode)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("%s holds %q %v", filepath.Base(path), got, err)
	}
}

func gone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s is still there: %v", filepath.Base(path), err)
	}
}

// A kill inside a replacement leaves the unpublished bytes beside the record.
// Whatever they claim, the record stays the only truth.
func TestFreshStartMovesAnUnpublishedStageAside(t *testing.T) {
	s := killed(t)
	s.publish(t)
	receipt := domain.Receipt{Operation: domain.WriteKind, RelativePath: "file.md", Bytes: 12, AfterSHA256: strings.Repeat("b", 64)}
	completed, err := domain.Restore(s.prepared.Binding(), domain.Completed, &receipt, nil)
	if err != nil {
		t.Fatal(err)
	}
	unpublished, err := encode(completed)
	if err != nil {
		t.Fatal(err)
	}
	write(t, s.journal(s.stage()), unpublished, 0600)
	// The previous release inspects the Computer root and the profile by their
	// exact names, so neither may gain one.
	root, profile := entries(t, s.root.Path), entries(t, filepath.Dir(s.root.Path))
	r := s.starts(t)
	if now := entries(t, s.root.Path); !slices.Equal(now, root) {
		t.Fatalf("the Computer root held %v, holds %v", root, now)
	}
	if now := entries(t, filepath.Dir(s.root.Path)); !slices.Equal(now, profile) {
		t.Fatalf("the profile held %v, holds %v", profile, now)
	}
	gone(t, s.journal(s.stage()))
	holds(t, s.aside(s.stage()), string(unpublished))
	holds(t, s.journal(s.key), string(s.raw))
	info, err := os.Lstat(s.directory())
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatal("the directory of the stage files is not private", err)
	}
	s.unrepeated(t, r)
}

// A kill between the link and the removal of a first publication leaves one
// file under two names. Only the stage name goes: moving it would keep the
// record's second link, and the record would never be readable again.
func TestFreshStartDropsTheSecondNameOfAPublishedRecord(t *testing.T) {
	s := killed(t)
	s.publish(t)
	if err := os.Link(s.journal(s.key), s.journal(s.stage())); err != nil {
		t.Fatal(err)
	}
	r := s.starts(t)
	gone(t, s.journal(s.stage()))
	holds(t, s.journal(s.key), string(s.raw))
	s.unrepeated(t, r)
	// Nothing moved, so no directory was made for it.
	gone(t, s.directory())
}

// A kill before the first publication leaves no record at all. The half-written
// bytes are kept, never published; the operation never ran.
func TestFreshStartMovesAStageOfNoRecordAside(t *testing.T) {
	for name, content := range map[string]string{"empty": "", "half": `{"schemaVersion":3,`} {
		t.Run(name, func(t *testing.T) {
			s := killed(t)
			write(t, s.journal(s.stage()), []byte(content), 0600)
			r := s.starts(t)
			holds(t, s.aside(s.stage()), content)
			gone(t, s.journal(s.key))
			if record, err := r.Load(context.Background(), s.prepared.Binding().Identity); err != nil || record != nil {
				t.Fatal("an unpublished operation has a record", record, err)
			}
		})
	}
}

func TestTwoFreshStartsInARowKeepTheStageAside(t *testing.T) {
	s := killed(t)
	s.publish(t)
	write(t, s.journal(s.stage()), []byte("first"), 0600)
	if err := s.starts(t).Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.starts(t).Close(); err != nil {
		t.Fatal(err)
	}
	holds(t, s.aside(s.stage()), "first")
	// A later kill adds to what an earlier one left.
	second := "." + s.key + ".tmp-8899aabbccddeeff"
	write(t, s.journal(second), []byte("second"), 0600)
	r := s.starts(t)
	holds(t, s.aside(s.stage()), "first")
	holds(t, s.aside(second), "second")
	s.unrepeated(t, r)
}

// Anything else in the journal refuses the fresh start as before, and the
// stage that could have been moved stays where it is too.
func TestFreshStartMovesNothingBesideAnUnexpectedEntry(t *testing.T) {
	other := "." + strings.Repeat("c", 64) + ".json" + leftoverSuffix
	cases := map[string]func(t *testing.T, s *killedStore){
		"foreign name": func(t *testing.T, s *killedStore) { write(t, s.journal("notes.txt"), []byte("x"), 0600) },
		"short suffix": func(t *testing.T, s *killedStore) { write(t, s.journal(other[:len(other)-1]), []byte("x"), 0600) },
		"upper suffix": func(t *testing.T, s *killedStore) {
			write(t, s.journal(strings.TrimSuffix(other, leftoverSuffix)+".tmp-00112233445566AA"), []byte("x"), 0600)
		},
		"symlink": func(t *testing.T, s *killedStore) {
			if err := os.Symlink(s.journal(s.key), s.journal(other)); err != nil {
				t.Fatal(err)
			}
		},
		"wrong mode": func(t *testing.T, s *killedStore) {
			write(t, s.journal(other), []byte("x"), 0600)
			if err := os.Chmod(s.journal(other), 0640); err != nil {
				t.Fatal(err)
			}
		},
		"directory": func(t *testing.T, s *killedStore) {
			if err := os.Mkdir(s.journal(other), 0700); err != nil {
				t.Fatal(err)
			}
		},
		"pipe": func(t *testing.T, s *killedStore) {
			if err := unix.Mkfifo(s.journal(other), 0600); err != nil {
				t.Fatal(err)
			}
		},
		"too large": func(t *testing.T, s *killedStore) {
			write(t, s.journal(other), make([]byte, maxRecordBytes+1), 0600)
		},
		"a second name outside the journal": func(t *testing.T, s *killedStore) {
			write(t, filepath.Join(s.root.Path, "elsewhere"), []byte("x"), 0600)
			if err := os.Link(filepath.Join(s.root.Path, "elsewhere"), s.journal(other)); err != nil {
				t.Fatal(err)
			}
		},
		"a second name on another key's record": func(t *testing.T, s *killedStore) {
			if err := os.Link(s.journal(s.key), s.journal(other)); err != nil {
				t.Fatal(err)
			}
		},
		"three names": func(t *testing.T, s *killedStore) {
			for _, name := range []string{"." + s.key + ".tmp-aaaaaaaaaaaaaaaa", "." + s.key + ".tmp-bbbbbbbbbbbbbbbb"} {
				if err := os.Link(s.journal(s.key), s.journal(name)); err != nil {
					t.Fatal(err)
				}
			}
		},
		"a record that is not private": func(t *testing.T, s *killedStore) {
			if err := os.Chmod(s.journal(s.key), 0640); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			s := killed(t)
			s.publish(t)
			write(t, s.journal(s.stage()), []byte("x"), 0600)
			spoil(t, s)
			s.refusesUnmoved(t)
		})
	}
}

// The move is refused: the start refuses as before and nothing changed place.
func TestFreshStartRefusesWhenTheStageCannotBeMoved(t *testing.T) {
	cases := map[string]func(t *testing.T, s *killedStore){
		"a file in the directory's place": func(t *testing.T, s *killedStore) {
			write(t, s.directory(), []byte("x"), 0600)
		},
		"a directory others can read": func(t *testing.T, s *killedStore) {
			if err := os.Mkdir(s.directory(), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(s.directory(), 0755); err != nil {
				t.Fatal(err)
			}
		},
		"a link to another directory": func(t *testing.T, s *killedStore) {
			if err := os.Symlink(t.TempDir(), s.directory()); err != nil {
				t.Fatal(err)
			}
		},
		"a state directory others can read": func(t *testing.T, s *killedStore) {
			if err := os.Chmod(s.state(), 0755); err != nil {
				t.Fatal(err)
			}
		},
		"the name is taken": func(t *testing.T, s *killedStore) {
			if err := os.Mkdir(s.directory(), 0700); err != nil {
				t.Fatal(err)
			}
			write(t, s.aside(s.stage()), []byte("earlier"), 0600)
		},
	}
	for name, block := range cases {
		t.Run(name, func(t *testing.T) {
			s := killed(t)
			s.publish(t)
			write(t, s.journal(s.stage()), []byte("x"), 0600)
			block(t, s)
			s.refusesUnmoved(t)
		})
	}
}

// Only the installed layout has a state directory to move into. A Computer root
// anywhere else refuses as before and nothing is written beside or above it.
func TestFreshStartMovesNothingOutsideTheInstalledLayout(t *testing.T) {
	for name, path := range map[string][]string{
		"another root":    {"state", "go-core", "other"},
		"another profile": {"state", "other", "computer"},
	} {
		t.Run(name, func(t *testing.T) {
			s := killed(t)
			s.root = installedStore(t, path...)
			s.publish(t)
			write(t, s.journal(s.stage()), []byte("x"), 0600)
			s.refusesUnmoved(t)
			gone(t, s.directory())
		})
	}
}

// Only a fresh start moves anything.
func TestOtherReadersLeaveTheStageAndRefuse(t *testing.T) {
	s := killed(t)
	s.publish(t)
	write(t, s.journal(s.stage()), []byte("x"), 0600)
	r, err := New(context.Background(), s.root)
	if err != nil {
		t.Fatal(err)
	}
	before := settledNativeSnapshot(t, s.root.Path)
	if unknown, err := r.FreshHistory(context.Background(), false, s.selection); unknown || err != nil {
		t.Fatal(unknown, err)
	}
	_, err = r.InspectStagingProcesses(context.Background(), s.selection)
	code(t, err, "COMPUTER_MUTATION_STORE_NOT_SETTLED")
	_, err = r.InspectFreshProcesses(context.Background(), s.selection)
	code(t, err, "COMPUTER_MUTATION_STORE_NOT_SETTLED")
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	settledNativePreserved(t, s.root.Path, before)
}

// Another process holding the writer lock keeps this one from opening the
// store, so it can move nothing.
func TestAHeldWriterLockKeepsTheStageInPlace(t *testing.T) {
	if path := os.Getenv("FAROL_TEST_HOLD_WRITER_LOCK"); path != "" {
		holdWriterLock(path)
		return
	}
	s := killed(t)
	s.publish(t)
	write(t, s.journal(s.stage()), []byte("x"), 0600)
	holder := exec.Command(os.Args[0], "-test.run=^TestAHeldWriterLockKeepsTheStageInPlace$")
	holder.Env = []string{"FAROL_TEST_HOLD_WRITER_LOCK=" + filepath.Join(s.root.Path, writerName)}
	release, err := holder.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	said, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = release.Close()
		if err := holder.Wait(); err != nil {
			t.Error(err)
		}
	}()
	if line, err := bufio.NewReader(said).ReadString('\n'); err != nil || line != "held\n" {
		t.Fatalf("the other process does not hold the lock: %q %v", line, err)
	}
	before := settledNativeSnapshot(t, s.root.Path)
	_, err = New(context.Background(), s.root)
	code(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	settledNativePreserved(t, s.root.Path, before)
}

// holdWriterLock is the other process: it holds the lock until its input ends.
func holdWriterLock(path string) {
	lock, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil || unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		os.Exit(1)
	}
	_, _ = os.Stdout.WriteString("held\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = lock.Close()
}

// A kill while a command's output is saved leaves the reservation, the chunks
// that were published and at most one stage file: of a chunk or of the terminal
// result that would name them. The next start runs, the command stays unknown
// and what was saved of its output is never a result.
func TestFreshStartRunsOverAKilledOutputPublication(t *testing.T) {
	for _, kill := range []string{"before the terminal replaced the reservation", "inside a chunk publication"} {
		for _, writes := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, write %t", kill, writes), func(t *testing.T) {
				value := terminalValue([]byte("saved output"), []byte("saved error"))
				value.Intent.Seal.Write = writes
				id := processIdentity(value.Scope, value.Intent.OperationID)
				key, err := recordKey(id)
				if err != nil {
					t.Fatal(err)
				}
				reserved, err := encodeProcess(value.Scope, value.Intent)
				if err != nil {
					t.Fatal(err)
				}
				terminal, chunks, err := encodeProcessTerminal(value)
				if err != nil || len(chunks) != 2 {
					t.Fatal(len(chunks), err)
				}
				root := installedStore(t, "state", "go-core", "computer")
				s := &killedStore{root: root, selection: SettledSelection{OwnerID: id.OwnerID, ProfileID: id.ProfileID, ComputerID: id.ComputerID}, key: key}
				publish := func(name string, raw []byte) { write(t, s.journal(name), raw, 0600) }
				publish(key, reserved)
				publish(chunks[0].key, chunks[0].raw)
				stage, staged := "."+key+leftoverSuffix, terminal
				if kill == "inside a chunk publication" {
					stage, staged = "."+chunks[1].key+leftoverSuffix, chunks[1].raw[:len(chunks[1].raw)/2]
				} else {
					publish(chunks[1].key, chunks[1].raw)
				}
				publish(stage, staged)

				r := s.starts(t)
				gone(t, s.journal(stage))
				holds(t, s.aside(stage), string(staged))
				holds(t, s.journal(key), string(reserved))
				holds(t, s.journal(chunks[0].key), string(chunks[0].raw))
				if unknown, err := r.InspectFreshProcesses(context.Background(), s.selection); err != nil || unknown != writes {
					t.Fatalf("the earlier command reads %t %v", unknown, err)
				}
				if result, err := r.LoadProcessTerminal(context.Background(), id); err != nil || result != nil {
					t.Fatalf("an unsaved result was read: %v %v", result, err)
				}
				// The reads of the running engine accept the same store. A write
				// withholds staging as any reservation of one does.
				if eligible, err := r.InspectStagingProcesses(context.Background(), s.selection); err != nil || eligible == writes {
					t.Fatalf("staging reads %t %v", eligible, err)
				}
				if _, err := r.ListSelfTests(context.Background(), id.OwnerID, id.ProfileID, id.ComputerID); err != nil {
					t.Fatalf("the self-test inventory refused: %v", err)
				}
			})
		}
	}
}

// earlier makes the directory that builds no release carried kept the set-aside
// stage files in, with one file of each name.
func (s *killedStore) earlier(t *testing.T, mode os.FileMode, names ...string) string {
	t.Helper()
	directory := filepath.Join(s.root.Path, earlierAside)
	if err := os.Mkdir(directory, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, mode); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		write(t, filepath.Join(directory, name), []byte("kept "+name), 0600)
	}
	return directory
}

func TestFreshStartMovesTheEarlierDirectoryOfStageFiles(t *testing.T) {
	s := killed(t)
	s.publish(t)
	names := []string{s.stage(), "." + s.key + ".tmp-8899aabbccddeeff"}
	old := s.earlier(t, 0700, names...)
	s.unrepeated(t, s.starts(t))
	gone(t, old)
	for _, name := range names {
		holds(t, s.aside(name), "kept "+name)
	}
}

func TestFreshStartRemovesAnEmptyEarlierDirectory(t *testing.T) {
	s := killed(t)
	old := s.earlier(t, 0700)
	s.starts(t)
	gone(t, old)
	gone(t, s.directory())
}

// What is not the set-aside files alone stays where it is, for the inspections
// to refuse as they did.
func TestFreshStartLeavesAnEarlierDirectoryItCannotProve(t *testing.T) {
	for name, arrange := range map[string]func(*testing.T, *killedStore) string{
		"foreign name": func(t *testing.T, s *killedStore) string {
			return s.earlier(t, 0700, s.stage(), "notes")
		},
		"open directory": func(t *testing.T, s *killedStore) string {
			return s.earlier(t, 0755, s.stage())
		},
		"open file": func(t *testing.T, s *killedStore) string {
			old := s.earlier(t, 0700, s.stage())
			if err := os.Chmod(filepath.Join(old, s.stage()), 0644); err != nil {
				t.Fatal(err)
			}
			return old
		},
		"second name": func(t *testing.T, s *killedStore) string {
			old := s.earlier(t, 0700, s.stage())
			if err := os.Link(filepath.Join(old, s.stage()), filepath.Join(s.state(), "other")); err != nil {
				t.Fatal(err)
			}
			return old
		},
		"link": func(t *testing.T, s *killedStore) string {
			target := filepath.Join(s.state(), "other")
			if err := os.Mkdir(target, 0700); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(target, s.stage()), []byte("kept"), 0600)
			old := filepath.Join(s.root.Path, earlierAside)
			if err := os.Symlink(target, old); err != nil {
				t.Fatal(err)
			}
			return old
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := killed(t)
			old := arrange(t, s)
			before := entries(t, old)
			s.starts(t)
			if after := entries(t, old); !slices.Equal(before, after) {
				t.Fatalf("the earlier directory changed: %v, then %v", before, after)
			}
			gone(t, s.directory())
		})
	}
}
