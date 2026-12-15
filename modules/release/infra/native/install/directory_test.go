package install

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

func TestPrivateDirectory(t *testing.T) {
	root := t.TempDir()
	private := filepath.Join(root, "private")
	if err := os.Mkdir(private, 0700); err != nil {
		t.Fatal(err)
	}
	if err := (Files{}).PrivateDirectory(private); err != nil {
		t.Fatalf("private directory refused: %v", err)
	}
	shared := filepath.Join(root, "shared")
	if err := os.Mkdir(shared, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0750); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(private, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{shared, link, file, filepath.Join(root, "missing")} {
		if err := (Files{}).PrivateDirectory(path); code(err) != "INSTALL_PRIVATE_DIRECTORY_INVALID" {
			t.Fatalf("%s: %v", path, err)
		}
	}
}

func TestEmptySlot(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "Farol.app")
	if err := (Files{}).EmptySlot(app); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(app, 0700); err != nil {
		t.Fatal(err)
	}
	if err := (Files{}).EmptySlot(app); code(err) != "INSTALL_OCCUPIED_SLOT_UNSUPPORTED" {
		t.Fatalf("occupied slot admitted: %v", err)
	}
	if err := os.Remove(app); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, app); err != nil {
		t.Fatal(err)
	}
	if err := (Files{}).EmptySlot(app); code(err) != "INSTALL_OCCUPIED_SLOT_UNSUPPORTED" {
		t.Fatalf("symlink slot admitted: %v", err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := (Files{}).EmptySlot(filepath.Join(file, "Farol.app")); code(err) != "INSTALL_SLOT_UNAVAILABLE" {
		t.Fatalf("unobservable slot: %v", err)
	}
}

func TestDirectoryIdentity(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "dir")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := openDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	id, err := identity(f)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	st := info.Sys().(*syscall.Stat_t)
	if id.Device != strconv.FormatUint(uint64(st.Dev), 10) || id.Inode != strconv.FormatUint(uint64(st.Ino), 10) {
		t.Fatalf("identity = %+v, want %d/%d", id, st.Dev, st.Ino)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, file, filepath.Join(root, "missing")} {
		if f, err := openDirectory(path); code(err) != "INSTALL_DIRECTORY_UNAVAILABLE" {
			if f != nil {
				f.Close()
			}
			t.Fatalf("%s: %v", path, err)
		}
	}
	closed, err := openDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	if _, err := identity(closed); code(err) != "INSTALL_IDENTITY_UNAVAILABLE" {
		t.Fatalf("closed directory identity: %v", err)
	}
}
