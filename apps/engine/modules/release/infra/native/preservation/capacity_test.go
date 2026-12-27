//go:build darwin || linux

package preservation

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCapacityEstimate(t *testing.T) {
	const block = uint64(4096)
	base := uint64(4*(4*4096+4096) + 1024*1024)
	for _, tc := range []struct {
		bytes int64
		want  uint64
	}{{0, base}, {1, base + block}, {4096, base + block}, {4097, base + 2*block}} {
		got, err := capacityRequired(block, budget{bytes: tc.bytes})
		if err != nil || got != tc.want {
			t.Fatalf("bytes %d: got %d, %v; want %d", tc.bytes, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		block uint64
		b     budget
	}{
		{0, budget{}}, {511, budget{}}, {1024*1024 + 1, budget{}},
		{block, budget{bytes: -1}}, {block, budget{bytes: math.MaxInt64}},
		{block, budget{entries: -1}}, {block, budget{entries: math.MaxInt}},
	} {
		if _, err := capacityRequired(tc.block, tc.b); err == nil {
			t.Fatalf("accepted invalid input: %+v", tc)
		}
	}
	if capacityEnough(block, math.MaxUint64, budget{}) == nil || capacityEnough(block, math.MaxInt64, budget{}) == nil {
		t.Fatal("accepted overflowing availability")
	}
	if capacityEnough(block, base/block-1, budget{}) == nil || capacityEnough(block, base/block, budget{}) != nil {
		t.Fatal("capacity threshold incorrect")
	}
}

func TestCapacityParent(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	if err := preflightSpace(f, st, budget{}); err != nil {
		t.Fatalf("private directory: %v", err)
	}
	changed := st
	changed.Ino++
	if preflightSpace(f, changed, budget{}) == nil || preflightSpace(nil, st, budget{}) == nil {
		t.Fatal("accepted invalid parent")
	}
	changed = st
	changed.Gid++
	if preflightSpace(f, changed, budget{}) == nil {
		t.Fatal("accepted changed group")
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	if preflightSpace(f, st, budget{}) == nil {
		t.Fatal("accepted non-private directory")
	}
	file, err := os.Create(filepath.Join(dir, "file"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := unix.Fstat(int(file.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	if preflightSpace(file, st, budget{}) == nil {
		t.Fatal("accepted regular file")
	}
}

func TestRoomAsksForBothFoldersOnly(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"app", "profile"} {
		if err := errors.Join(os.Mkdir(filepath.Join(root, name), 0700), os.WriteFile(filepath.Join(root, name, "data"), make([]byte, 3<<20), 0600)); err != nil {
			t.Fatal(err)
		}
	}
	parent, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	for _, tc := range []struct {
		name    string
		profile string
		blocks  uint64
		full    bool
	}{
		{"both fit", "profile", 2048, false},
		{"one would fit", "profile", 1280, true},
		{"an unreadable profile counts for nothing", "absent", 1280, false},
		{"not even the application fits", "absent", 512, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := room(t.Context(), filepath.Join(root, "app"), filepath.Join(root, tc.profile), parent, func(_ int, st *unix.Statfs_t) error {
				st.Bsize, st.Bavail = 4096, tc.blocks
				return nil
			})
			if errors.Is(err, unix.ENOSPC) != tc.full || (err != nil) != tc.full {
				t.Fatal(err)
			}
		})
	}
	if err := Room(t.Context(), filepath.Join(root, "app"), filepath.Join(root, "profile"), parent); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 2 {
		t.Fatal("the question wrote something", err)
	}
}
