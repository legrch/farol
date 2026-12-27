//go:build darwin || linux

package preservation

import (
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
