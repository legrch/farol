//go:build darwin

package process

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// Disposable files only: the measurement opens read-only and runs nothing.
func TestMeasuredFileRefusesWritableParentsSymlinksAndBadSizes(t *testing.T) {
	// Every ancestor must be protected, which an inherited TMPDIR does not promise.
	caches, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(caches, "farol-measured-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "image")
	if err := os.WriteFile(path, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("payload"))
	facts, err := platformMeasuredFile(context.Background(), path, 1, 7)
	if err != nil || facts.path != path || facts.size != 7 || facts.sha256 != hex.EncodeToString(sum[:]) || facts.links != 1 || facts.uid != uint32(os.Geteuid()) {
		t.Fatal(facts, err)
	}
	for _, bounds := range [][2]int64{{8, 16}, {1, 6}} {
		if _, err := platformMeasuredFile(context.Background(), path, bounds[0], bounds[1]); err == nil {
			t.Fatal("size outside bounds accepted", bounds)
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := platformMeasuredFile(context.Background(), link, 1, 7); err == nil {
		t.Fatal("symlink measured")
	}
	if err := os.Chmod(root, 0770); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(root, 0700)
	if parent, err := platformProtectedParent(path); err == nil {
		parent.Close()
		t.Fatal("group-writable parent accepted")
	}
}
