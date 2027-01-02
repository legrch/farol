//go:build darwin || linux

package lease

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

var background = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// state is a state directory that does not exist yet, and its lease file.
func state(t *testing.T) (string, string) {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "farol-state")
	return directory, filepath.Join(directory, fileName)
}

func opened(t *testing.T, directory, role string) *Lease {
	t.Helper()
	l, err := New(directory, "build", role)
	must(t, err)
	return l
}

func taken(t *testing.T, l *Lease) *Held {
	t.Helper()
	held, busy, err := l.Acquire(background)
	if held == nil || busy || err != nil {
		t.Fatal("not taken", busy, err)
	}
	t.Cleanup(func() { held.Release() })
	return held
}

func busyNow(t *testing.T, l *Lease) {
	t.Helper()
	held, busy, err := l.Acquire(background)
	if held != nil || !busy || err != nil {
		t.Fatal("not busy", held, busy, err)
	}
}

// Every role excludes every role, its own too, in one process.
func TestOneHolderAtATime(t *testing.T) {
	directory, path := state(t)
	l := opened(t, directory, "admission")
	if _, err := os.Lstat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("construction touched the disk", err)
	}
	for _, holder := range []string{"admission", "promotion"} {
		held := taken(t, opened(t, directory, holder))
		busyNow(t, l)
		busyNow(t, opened(t, directory, "promotion"))
		text, err := os.ReadFile(path)
		must(t, err)
		if !bytes.Contains(text, []byte(`"role":"`+holder+`"`)) || bytes.Count(text, []byte{'\n'}) != 1 {
			t.Fatalf("%q", text)
		}
		must(t, held.Verify())
		must(t, held.Release())
	}
	for made, mode := range map[string]os.FileMode{
		directory: os.ModeDir | 0o700,
		path:      0o600,
	} {
		if info, err := os.Stat(made); err != nil || info.Mode() != mode {
			t.Fatal(made, err)
		}
	}
}

func TestReleaseEmptiesAndKeepsTheFileOnce(t *testing.T) {
	directory, path := state(t)
	l := opened(t, directory, "admission")
	held := taken(t, l)
	before, err := os.Stat(path)
	must(t, err)
	must(t, held.Release())
	after, err := os.Stat(path)
	must(t, err)
	if !os.SameFile(before, after) || after.Size() != 0 {
		t.Fatal("the file was replaced or keeps its record", after.Size())
	}
	if err := held.Verify(); !errors.Is(err, ErrLost) {
		t.Fatal(err)
	}
	next := taken(t, l)
	// A second release of the old hold takes nothing from the new one.
	must(t, held.Release())
	busyNow(t, l)
	must(t, next.Verify())
}

func TestAFailedReleaseStillGivesTheLockUp(t *testing.T) {
	directory, _ := state(t)
	l := opened(t, directory, "admission")
	held := taken(t, l)
	// Nothing can be truncated through a closed descriptor.
	must(t, held.file.Close())
	if err := held.Release(); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	must(t, held.Release())
	taken(t, l)
}

func TestTheWaitIsATenthOfASecondInFiveMillisecondSteps(t *testing.T) {
	directory, _ := state(t)
	held := taken(t, opened(t, directory, "promotion"))
	l := opened(t, directory, "admission")
	var waited []time.Duration
	l.wait = func(_ <-chan struct{}, d time.Duration) { waited = append(waited, d) }
	busyNow(t, l)
	if !slices.Equal(waited, slices.Repeat([]time.Duration{pause}, 20)) || pause != 5*time.Millisecond {
		t.Fatal(waited)
	}
	// The last attempt still takes a lease given up just before it.
	waited = nil
	l.wait = func(<-chan struct{}, time.Duration) {
		if waited = append(waited, pause); len(waited) == 20 {
			must(t, held.Release())
		}
	}
	taken(t, l)
}

func TestTheWaitHonoursTheContext(t *testing.T) {
	directory, _ := state(t)
	taken(t, opened(t, directory, "promotion"))
	l := opened(t, directory, "admission")
	ctx, cancel := context.WithCancel(background)
	waits := 0
	l.wait = func(done <-chan struct{}, _ time.Duration) {
		waits++
		cancel()
		// The real wait returns at once when the context is done.
		sleep(done, time.Hour)
	}
	held, busy, err := l.Acquire(ctx)
	if held != nil || busy || !errors.Is(err, context.Canceled) || waits != 1 {
		t.Fatal(held, busy, err, waits)
	}
	untouched, _ := state(t)
	if _, _, err := opened(t, untouched, "admission").Acquire(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(untouched); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a cancelled request made the directory", err)
	}
}

// Every refusal after the open gives the lock up again: once the fault is
// repaired the same path can be taken.
func TestAnUnsafeFileIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		spoil  func(t *testing.T, path string)
		repair func(t *testing.T, path string)
	}{
		"readable by others": {
			func(t *testing.T, path string) { must(t, os.Chmod(path, 0o640)) },
			func(t *testing.T, path string) { must(t, os.Chmod(path, 0o600)) },
		},
		"a second link": {
			func(t *testing.T, path string) { must(t, os.Link(path, path+".link")) },
			func(t *testing.T, path string) { must(t, os.Remove(path+".link")) },
		},
		"a symlink": {
			func(t *testing.T, path string) {
				must(t, os.Rename(path, path+".real"))
				must(t, os.Symlink(path+".real", path))
			},
			func(t *testing.T, path string) { must(t, os.Rename(path+".real", path)) },
		},
		"a directory": {
			func(t *testing.T, path string) {
				must(t, os.Remove(path))
				must(t, os.Mkdir(path, 0o700))
			},
			func(t *testing.T, path string) { must(t, os.Remove(path)) },
		},
		"a directory others can read": {
			func(t *testing.T, path string) { must(t, os.Chmod(filepath.Dir(path), 0o750)) },
			func(t *testing.T, path string) { must(t, os.Chmod(filepath.Dir(path), 0o700)) },
		},
		"a symlink for the directory": {
			func(t *testing.T, path string) {
				directory := filepath.Dir(path)
				must(t, os.Rename(directory, directory+".real"))
				must(t, os.Symlink(directory+".real", directory))
			},
			func(t *testing.T, path string) {
				directory := filepath.Dir(path)
				must(t, os.Remove(directory))
				must(t, os.Rename(directory+".real", directory))
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			directory, path := state(t)
			l := opened(t, directory, "admission")
			must(t, taken(t, l).Release())
			c.spoil(t, path)
			held, busy, err := l.Acquire(background)
			if held != nil || busy || !errors.Is(err, ErrUnsafe) {
				t.Fatal(held, busy, err)
			}
			c.repair(t, path)
			taken(t, l)
		})
	}
}

// A pipe is refused without waiting for its other end. macOS cannot lock one,
// so which of the two values it gets depends on the system.
func TestAPipeIsRefused(t *testing.T) {
	directory, path := state(t)
	must(t, os.MkdirAll(directory, 0o700))
	must(t, unix.Mkfifo(path, 0o600))
	held, busy, err := opened(t, directory, "admission").Acquire(background)
	if held != nil || busy || !errors.Is(err, ErrUnsafe) && !errors.Is(err, ErrUnavailable) {
		t.Fatal(held, busy, err)
	}
}

func TestAFailedRecordGivesTheLockUp(t *testing.T) {
	directory, _ := state(t)
	l := opened(t, directory, "admission")
	full := errors.New("full")
	l.write = func(*os.File, []byte) error { return full }
	held, busy, err := l.Acquire(background)
	if held != nil || busy || !errors.Is(err, ErrUnavailable) || !errors.Is(err, full) {
		t.Fatal(held, busy, err)
	}
	taken(t, opened(t, directory, "admission"))
}

func TestAStateDirectoryThatCannotBeMadeIsUnavailable(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "file")
	must(t, os.WriteFile(parent, nil, 0o600))
	_, _, err := opened(t, filepath.Join(parent, "farol-state"), "admission").Acquire(background)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestVerifyComparesTheNamedFileWithTheHeldOne(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, path string){
		"removed": func(t *testing.T, path string) { must(t, os.Remove(path)) },
		"replaced": func(t *testing.T, path string) {
			must(t, os.WriteFile(path+".next", nil, 0o600))
			must(t, os.Rename(path+".next", path))
		},
		"linked twice": func(t *testing.T, path string) { must(t, os.Link(path, path+".link")) },
		"moved behind a symlink": func(t *testing.T, path string) {
			must(t, os.Rename(path, path+".real"))
			must(t, os.Symlink(path+".real", path))
		},
	} {
		t.Run(name, func(t *testing.T) {
			directory, path := state(t)
			held := taken(t, opened(t, directory, "admission"))
			must(t, held.Verify())
			change(t, path)
			if err := held.Verify(); !errors.Is(err, ErrLost) {
				t.Fatal(err)
			}
		})
	}
}
