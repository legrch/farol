//go:build darwin || linux

package scratch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Every owner has a 5s context, bounded inventories and exactly one allocation
// attempt. The owner keeps its directory whatever the outcome; the test's own
// parent goes with the test. Exit and drain are fixture facts: no client runs.
func TestNativeTaskReadScratchRetention(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"empty", "unexpected-content", "changed-mode", "cancelled-observation"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			q := New(parent)
			closed := false
			// All fixture consumers are synchronous. With no launched client or
			// handlers, both original joins are separately known fixture facts.
			joins := Joined{OriginalClientExit: true, ReadHandlersDrained: true}
			t.Cleanup(func() {
				if !closed {
					closed = true
					r, e := q.Close(context.Background(), joins)
					t.Logf("Retained failed/unknown artifact: %+v", r)
					if e != nil {
						t.Errorf("one-shot original descriptor close: %v", e)
					}
				}
			})
			root, err := q.Open(ctx)
			if err != nil {
				t.Fatal("one-shot qualification; artifact retained", err)
			}
			t.Logf("Fresh scratch retained regardless of outcome: %+v", root)
			var original unix.Stat_t
			if e := unix.Lstat(root.Path, &original); e != nil || uint64(original.Dev) != root.Device || original.Ino != root.Inode || original.Uid != root.OwnerUID || uint32(original.Mode)&07777 != 0700 {
				t.Fatal("native scratch identity/mode observation failed", e)
			}
			var expected Code
			switch kind {
			case "unexpected-content":
				// A single explicitly owned marker is preserved, including any
				// partial write or failed/unknown close. Never replace or retry.
				f, e := os.OpenFile(filepath.Join(root.Path, "retained-fixture-marker"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
				if e != nil {
					t.Fatal(e)
				}
				_, writeErr := f.WriteString("Disposable retention fixture; no provider state.\n")
				if e := errors.Join(writeErr, f.Close()); e != nil {
					t.Fatal("marker effect retained", e)
				}
				expected = NonEmpty
			case "changed-mode":
				if e := unix.Chmod(root.Path, 0500); e != nil {
					t.Fatal("changed-mode fixture retained", e)
				}
				expected = Changed
			case "cancelled-observation":
				cancel()
				expected = Unavailable
			}
			closed = true
			r, err := q.Close(ctx, joins)
			t.Logf("Final retained original artifact and descriptor result: %+v", r)
			if expected == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, expected) {
				t.Fatalf("expected %s, got %v", expected, err)
			}
			if !r.Released || r.Child != root || r.Observation != expected {
				t.Fatal("original descriptor release not confirmed", r, err)
			}
			var retained unix.Stat_t
			if e := unix.Lstat(root.Path, &retained); e != nil || retained.Ino != original.Ino || retained.Dev != original.Dev {
				t.Fatal("original artifact not retained", e)
			}
			r2, e2 := q.Close(context.Background(), joins)
			if r2 != r || e2 != err {
				t.Fatal("one-shot close result changed")
			}
		})
	}
}

func TestTaskReadScratchCPUDarwinChildName(t *testing.T) {
	native := nativeSystem()
	first, err := native.Name()
	if err != nil || !validName(first) {
		t.Fatal("native child name refused by its own rule", first, err)
	}
	if second, err := native.Name(); err != nil || second == first {
		t.Fatal("child name repeated", first, second, err)
	}
}

// The default native route on a disposable private parent: one real mkdir,
// held pins, empty inventory and a release that keeps the directory.
func TestTaskReadScratchNativeOpensAndKeepsItsDirectory(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	q := New(parent)
	joins := Joined{OriginalClientExit: true, ReadHandlersDrained: true}
	// Close is one decision, so after the one below this only repeats its result.
	t.Cleanup(func() {
		if _, err := q.Close(context.Background(), joins); err != nil {
			t.Error(err)
		}
	})
	root, err := q.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(root.Path) != parent || root.Mode != 0700 || root.OwnerUID != uint32(os.Geteuid()) {
		t.Fatalf("scratch = %+v", root)
	}
	r, err := q.Close(context.Background(), joins)
	if err != nil || !r.Released || !r.Qualified || r.Child != root {
		t.Fatal(r, err)
	}
	if info, err := os.Lstat(root.Path); err != nil || !info.IsDir() {
		t.Fatal("scratch was not kept", err)
	}
}
