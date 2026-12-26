//go:build unix

package verification

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
)

func TestOpenFolder(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "folder")
	if err := os.Mkdir(path, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	f, err := openFolder(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer f.close()
	for given, want := range map[string]error{filepath.Join(home, "none"): unix.ENOENT, filepath.Join(home, "link/folder"): errForeign, filepath.Join(home, "link"): errForeign} {
		if _, err := openFolder(given, false); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", given, err, want)
		}
	}
	if _, err := openFolder(path, true); !errors.Is(err, errForeign) {
		t.Errorf("a mode that is not 0700: %v", err)
	}
	if err := unchanged(f); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := unchanged(f); !errors.Is(err, errChanged) {
		t.Errorf("gone: %v", err)
	}
	if err := os.Mkdir(path, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := unchanged(f); !errors.Is(err, errChanged) {
		t.Errorf("another one: %v", err)
	}
}

func TestRemoveLeavesAFolderThatTookTheName(t *testing.T) {
	b := newBench(t, []byte("archive"), wrote, "")
	x := b.begin(t)
	if err := os.Rename(x.path, x.path+".old"); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(x.path, "foreign"), []byte("foreign"))
	if err := x.Remove(); err == nil {
		t.Fatal("removed")
	}
	if _, err := os.Stat(filepath.Join(x.path, "foreign")); err != nil {
		t.Error(err)
	}
}

func TestTheBundleStaysHeldUntilRemoval(t *testing.T) {
	for _, change := range []string{"same", "private", "group writable", "new directory", "link back", "writable", "extraction moved", "linked at entry"} {
		t.Run(change, func(t *testing.T) {
			b := newBench(t, []byte("archive"), wrote, "")
			x := b.begin(t)
			entry := filepath.Join(x.path, verification.App)
			if err := os.Mkdir(entry, 0755); err != nil {
				t.Fatal(err)
			}
			replace := func() {
				if err := os.Rename(entry, entry+".first"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(entry+".first", entry); err != nil {
					t.Fatal(err)
				}
			}
			if change == "private" {
				if err := os.Chmod(entry, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if change == "group writable" {
				if err := os.Chmod(entry, 0o775); err != nil {
					t.Fatal(err)
				}
				if x.PinBundle() == nil {
					t.Fatal("admitted a group-writable bundle")
				}
			} else if change == "linked at entry" {
				replace()
				if x.PinBundle() == nil {
					t.Fatal("pinned through a link")
				}
			} else {
				if err := x.PinBundle(); err != nil {
					t.Fatal(err)
				}
				switch change {
				case "new directory":
					if err := os.Rename(entry, entry+".first"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(entry, 0755); err != nil {
						t.Fatal(err)
					}
				case "link back":
					replace()
				case "writable":
					if err := os.Chmod(entry, 0777); err != nil {
						t.Fatal(err)
					}
				case "extraction moved":
					old := x.path + "-left"
					if err := os.Rename(x.path, old); err != nil {
						t.Fatal(err)
					}
					if x.SameBundle() {
						t.Fatal("followed a moved extraction")
					}
					if err := os.Rename(old, x.path); err != nil {
						t.Fatal(err)
					}
				}
				if x.SameBundle() != (change == "same" || change == "private" || change == "extraction moved") {
					t.Fatal("wrong bundle verdict")
				}
			}
			x.Close()
			if err := x.Remove(); err != nil || x.SameBundle() {
				t.Fatal("the folder stayed held", err)
			}
		})
	}
}
