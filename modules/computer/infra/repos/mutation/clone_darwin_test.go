//go:build darwin

package mutation

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func openTestDir(t *testing.T, path string) int {
	t.Helper()
	fd, err := unix.Open(path, dirFlags, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	return fd
}

func TestCloneFileKeepsBytesModeAndMtimeAndDoesNotShareWrites(t *testing.T) {
	base := t.TempDir()
	src, dst := filepath.Join(base, "src"), filepath.Join(base, "dst")
	for _, d := range []string{src, dst} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(src, "record.json")
	if err := os.WriteFile(file, []byte("original bytes\n"), 0600); err != nil {
		t.Fatal(err)
	}
	when := clockOrigin.Add(-9 * day)
	if err := os.Chtimes(file, when, when); err != nil {
		t.Fatal(err)
	}
	var want unix.Stat_t
	if err := unix.Lstat(file, &want); err != nil {
		t.Fatal(err)
	}
	sfd, dfd := openTestDir(t, src), openTestDir(t, dst)
	if err := cloneFile(sfd, "record.json", dfd, want, want.Uid); err != nil {
		t.Fatal(err)
	}
	var got unix.Stat_t
	if err := unix.Lstat(filepath.Join(dst, "record.json"), &got); err != nil || got.Mtim != want.Mtim || got.Nlink != 1 || got.Mode&07777 != 0600 {
		t.Fatalf("clone stat: %+v %v", got, err)
	}
	// Writing the clone must not change the source: copy-on-write.
	if err := os.WriteFile(filepath.Join(dst, "record.json"), []byte("changed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(file); !bytes.Equal(raw, []byte("original bytes\n")) {
		t.Fatal("the clone shares writes with the source")
	}
	// A second clone of the same name refuses rather than overwrite.
	if err := cloneFile(sfd, "record.json", dfd, want, want.Uid); err == nil {
		t.Fatal("clone replaced an existing file")
	}
}

func TestFullSyncWorksOnDirectoriesAndFiles(t *testing.T) {
	dir := t.TempDir()
	fd := openTestDir(t, dir)
	if err := fullSync(fd); err != nil {
		t.Fatal(err)
	}
}

func TestWriteFileAtPublishesWholeFilesOnly(t *testing.T) {
	dir := t.TempDir()
	fd := openTestDir(t, dir)
	if err := writeFileAt(fd, "plan.json", []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAt(fd, "plan.json", []byte("two")); err != nil {
		t.Fatal(err)
	}
	var s unix.Stat_t
	if err := unix.Fstat(fd, &s); err != nil {
		t.Fatal(err)
	}
	got, err := readFileAt(fd, "plan.json", s.Uid, 16)
	if err != nil || string(got) != "two" {
		t.Fatalf("read back %q %v", got, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("a temp file remains: %v", entries)
	}
	if _, err := readFileAt(fd, "plan.json", s.Uid, 2); err == nil {
		t.Fatal("read past its bound")
	}
}

func TestRemoveTreeUnlinksChildrenThenTheDirectoryAndStopsWhenCancelled(t *testing.T) {
	base := t.TempDir()
	tree := filepath.Join(base, "tree")
	if err := os.MkdirAll(filepath.Join(tree, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600; i++ {
		if err := os.WriteFile(filepath.Join(tree, "sub", string(rune('a'+i%26))+time.Duration(i).String()), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	fd := openTestDir(t, base)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := removeTree(cancelled, fd, "tree", 2); err == nil {
		t.Fatal("a cancelled removal finished")
	}
	if _, err := os.Stat(tree); err != nil {
		t.Fatal("a cancelled removal removed the directory")
	}
	if err := removeTree(context.Background(), fd, "tree", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tree); err == nil {
		t.Fatal("the tree remains")
	}
	if err := removeTree(context.Background(), fd, "tree", 2); err != nil {
		t.Fatalf("removing an absent tree must succeed: %v", err)
	}
}

func TestRemoveTreeRefusesAnUnexpectedlyDeepTree(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "a", "b", "c", "d"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := removeTree(context.Background(), openTestDir(t, base), "a", 2); err == nil {
		t.Fatal("removed a tree deeper than the run directory layout")
	}
}
