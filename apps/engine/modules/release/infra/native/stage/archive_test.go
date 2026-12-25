//go:build unix

package stage

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

const content = "fixture ZIP bytes"

func archiveOf(text string) download.Archive {
	sum := sha256.Sum256([]byte(text))
	return download.Archive{Size: int64(len(text)), SHA256: hex.EncodeToString(sum[:])}
}

func create(t *testing.T, s *Stage) (root string, file client.ArchiveFile) {
	t.Helper()
	root = privateRoot(t)
	file, err := s.Create(root)
	if err != nil {
		t.Fatal(err)
	}
	return root, file
}

// only is the one entry of the archive folder.
func only(t *testing.T, root string) string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, folder))
	if err != nil || len(entries) != 1 {
		t.Fatalf("folder holds %v, %v", entries, err)
	}
	return filepath.Join(root, folder, entries[0].Name())
}

func holdsText(t *testing.T, path, want string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != want {
		t.Errorf("%s holds %q, %v; want %q", path, data, err, want)
	}
}

func TestArchiveHashesWhatItWritesInShortSteps(t *testing.T) {
	s := New()
	write := s.system.write
	interruptions := 2
	s.system.write = func(fd int, p []byte) (int, error) {
		if interruptions > 0 {
			interruptions--
			return -1, unix.EINTR
		}
		return write(fd, p[:min(3, len(p))])
	}
	root, file := create(t, s)
	if count, err := file.Write([]byte(content)); err != nil || count != len(content) {
		t.Fatal(count, err)
	}
	if got := file.Got(); got != archiveOf(content) {
		t.Fatalf("got %+v", got)
	}
	if err := file.Sync(); err != nil {
		t.Fatal(err)
	}
	handle, err := file.Keep()
	if err != nil || handle != only(t, root) {
		t.Fatal(handle, err)
	}
	holdsText(t, handle, content)
}

func TestArchiveTellsAFullDiskFromAnotherFault(t *testing.T) {
	for fault, want := range map[error]selection.Refusal{unix.ENOSPC: selection.DiskFull, unix.EDQUOT: selection.DiskFull, unix.EIO: selection.Interrupted, nil: selection.Interrupted} {
		s := New()
		s.system.write = func(int, []byte) (int, error) { return 0, fault }
		root, file := create(t, s)
		_, err := file.Write([]byte(content))
		expect(t, err, want, false)
		if err := file.Empty(); err != nil {
			t.Error(err)
		}
		holdsText(t, only(t, root), "")
		if fault == nil {
			continue
		}
		s = New()
		s.system.sync = func(*os.File) error { return fault }
		_, file = create(t, s)
		expect(t, file.Sync(), want, false)
		// It cannot be emptied durably either, and says so.
		expect(t, file.Empty(), selection.Interrupted, true)
	}
}

func TestEmptyKeepsTheNameAndNoBytes(t *testing.T) {
	root, file := create(t, New())
	if _, err := file.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := file.Empty(); err != nil {
		t.Fatal(err)
	}
	holdsText(t, only(t, root), "")
}

// Whoever took the name, or the folder, keeps what they put there.
func TestAReplacedFileIsNeitherKeptNorTouched(t *testing.T) {
	for name, replace := range map[string]func(root, path string) error{
		"by a file": func(_, path string) error {
			if err := os.Remove(path); err != nil {
				return err
			}
			return os.WriteFile(path, []byte("foreign"), 0o600)
		},
		"by a link": func(root, path string) error {
			outside := filepath.Join(root, "outside.zip")
			if err := os.WriteFile(outside, []byte("foreign"), 0o600); err != nil {
				return err
			}
			if err := os.Remove(path); err != nil {
				return err
			}
			return os.Symlink(outside, path)
		},
		"with its folder": func(root, path string) error {
			directory := filepath.Dir(path)
			if err := os.Rename(directory, filepath.Join(root, "moved")); err != nil {
				return err
			}
			if err := os.Mkdir(directory, 0o700); err != nil {
				return err
			}
			return os.WriteFile(path, []byte("foreign"), 0o600)
		},
	} {
		for _, kept := range []bool{true, false} {
			t.Run(name, func(t *testing.T) {
				root, file := create(t, New())
				if _, err := file.Write([]byte(content)); err != nil {
					t.Fatal(err)
				}
				path := only(t, root)
				if err := replace(root, path); err != nil {
					t.Fatal(err)
				}
				if kept {
					_, err := file.Keep()
					expect(t, err, selection.Interrupted, true)
				} else {
					expect(t, file.Empty(), selection.Interrupted, true)
				}
				holdsText(t, path, "foreign")
			})
		}
	}
}

func TestASecondNameOrAWiderModeIsNoPrivateFile(t *testing.T) {
	for name, change := range map[string]func(string) error{
		"linked": func(path string) error { return os.Link(path, path+".second") },
		"shared": func(path string) error { return os.Chmod(path, 0o640) },
	} {
		t.Run(name, func(t *testing.T) {
			root, file := create(t, New())
			if err := change(only(t, root)); err != nil {
				t.Fatal(err)
			}
			_, err := file.Keep()
			expect(t, err, selection.Interrupted, true)
		})
	}
}

func TestACloseThatFailsIsUnknown(t *testing.T) {
	for _, kept := range []bool{true, false} {
		s := New()
		s.system.close = func(file *os.File) error { _ = file.Close(); return unix.EIO }
		_, file := create(t, s)
		if kept {
			_, err := file.Keep()
			expect(t, err, selection.Interrupted, true)
		} else {
			expect(t, file.Empty(), selection.Interrupted, true)
		}
	}
}
