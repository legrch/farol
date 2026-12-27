//go:build darwin || linux

package preservation

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func inventoryFixture(t *testing.T) (string, *os.File) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return root, f
}

func TestInventoryMetadataAndChanges(t *testing.T) {
	root, f := inventoryFixture(t)
	if err := os.Mkdir(filepath.Join(root, "dir"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dir", "file"), []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../target", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	b := &budget{}
	a, err := inventory(context.Background(), f, root, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 4 || a[0].path != "" || a[1].path != "dir" || a[2].path != "dir/file" || a[3].path != "link" || string(a[3].link) != "../target" || b.entries != 3 || b.bytes != 3 {
		t.Fatalf("unexpected inventory: %#v, %#v", a, b)
	}
	again, err := inventory(context.Background(), f, root, &budget{})
	if err != nil || !sameInventory(a, again) {
		t.Fatalf("unchanged inventory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "dir", "file"), []byte("more"), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err := inventory(context.Background(), f, root, &budget{})
	if err != nil || sameInventory(a, changed) {
		t.Fatalf("changed inventory: %v", err)
	}
	if _, err := f.Stat(); err != nil {
		t.Fatalf("borrowed root closed: %v", err)
	}
}

func TestInventoryRejectsUnsafeAndLimits(t *testing.T) {
	root, f := inventoryFixture(t)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("ab"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := inventory(context.Background(), f, root, &budget{entries: inventoryEntries}); err == nil {
		t.Fatal("entry budget accepted")
	}
	if _, err := inventory(context.Background(), f, root, &budget{bytes: inventoryTotalBytes - 1}); err == nil {
		t.Fatal("byte budget accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := inventory(ctx, f, root, &budget{}); err != context.Canceled {
		t.Fatalf("cancel: %v", err)
	}
	if err := os.Link(filepath.Join(root, "a"), filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	if _, err := inventory(context.Background(), f, root, &budget{}); err == nil {
		t.Fatal("hard link accepted")
	}
}

func TestInventoryRejectsWrongRootAndSymlinkParent(t *testing.T) {
	root, f := inventoryFixture(t)
	other, _ := inventoryFixture(t)
	if _, err := inventory(context.Background(), f, other, &budget{}); err == nil {
		t.Fatal("wrong root accepted")
	}
	alias := filepath.Join(filepath.Dir(root), "alias-inventory-test")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(alias) })
	if _, err := inventory(context.Background(), f, alias, &budget{}); err == nil {
		t.Fatal("symlink root accepted")
	}
}
