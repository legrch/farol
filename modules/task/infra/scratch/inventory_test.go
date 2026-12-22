//go:build darwin || linux

package scratch

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A disposable test directory only: the inventory reads the held descriptor and
// must leave the entry it refuses in place.
func TestTaskReadScratchCPUDarwinHeldInventory(t *testing.T) {
	dir := t.TempDir()
	held, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	native := nativeSystem()
	for range 2 {
		if err := native.Empty(int(held.Fd())); err != nil {
			t.Fatal("empty directory refused", err)
		}
	}
	marker := filepath.Join(dir, "marker")
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := native.Empty(int(held.Fd())); !errors.Is(err, NonEmpty) {
		t.Fatal("entry accepted", err)
	}
	if _, err := os.Lstat(marker); err != nil {
		t.Fatal("inventory removed the entry", err)
	}
}
