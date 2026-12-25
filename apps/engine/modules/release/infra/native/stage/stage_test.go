//go:build unix

package stage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func privateRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

func expect(t *testing.T, err error, refusal selection.Refusal, unknown bool) {
	t.Helper()
	var failure *download.Failure
	if !errors.As(err, &failure) || failure.Refusal != refusal || failure.Unknown != unknown {
		t.Errorf("failure = %v (%+v), want %s, unknown %v", err, failure, refusal, unknown)
	}
}

func TestCreateMakesOnePrivateFileThatRecoveryCanName(t *testing.T) {
	root := privateRoot(t)
	seen := map[string]bool{}
	for range 2 {
		file, err := New().Create(root)
		if err != nil {
			t.Fatal(err)
		}
		handle, err := file.Keep()
		if err != nil || seen[handle] || filepath.Dir(handle) != filepath.Join(root, folder) || !retainedForm.MatchString(filepath.Base(handle)) {
			t.Fatalf("handle = %q, %v", handle, err)
		}
		seen[handle] = true
		if info, err := os.Lstat(handle); err != nil || info.Mode() != 0o600 {
			t.Errorf("file = %v, %v", info, err)
		}
	}
	if info, err := os.Lstat(filepath.Join(root, folder)); err != nil || info.Mode() != os.ModeDir|0o700 {
		t.Errorf("folder = %v, %v", info, err)
	}
}

func TestCreateRefusesAFolderThatIsNotPrivate(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, root string) string{
		"relative": func(*testing.T, string) string { return "state" },
		"unclean":  func(_ *testing.T, root string) string { return root + "/../" + filepath.Base(root) },
		"missing":  func(_ *testing.T, root string) string { return filepath.Join(root, "none") },
		"open to others": func(t *testing.T, root string) string {
			if err := os.Chmod(root, 0o750); err != nil {
				t.Fatal(err)
			}
			return root
		},
		"behind a link": func(t *testing.T, root string) string {
			link := filepath.Join(root, "link")
			if err := os.Symlink(root, link); err != nil {
				t.Fatal(err)
			}
			return link
		},
		"a linked archive folder": func(t *testing.T, root string) string {
			if err := errors.Join(os.Mkdir(filepath.Join(root, "other"), 0o700), os.Symlink("other", filepath.Join(root, folder))); err != nil {
				t.Fatal(err)
			}
			return root
		},
		"a file for a folder": func(t *testing.T, root string) string {
			if err := os.WriteFile(filepath.Join(root, folder), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			return root
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := privateRoot(t)
			_, err := New().Create(prepare(t, root))
			expect(t, err, selection.StageUnavailable, false)
			if entries, _ := os.ReadDir(filepath.Join(root, "other")); len(entries) != 0 {
				t.Errorf("wrote through the link: %v", entries)
			}
		})
	}
}

func TestCreateTellsAFullDiskFromItsFolder(t *testing.T) {
	for name, row := range map[string]struct {
		folder, file error
		want         selection.Refusal
	}{
		"folder refused": {folder: unix.EACCES, want: selection.StageUnavailable},
		"folder full":    {folder: unix.ENOSPC, want: selection.DiskFull},
		"file refused":   {file: unix.EACCES, want: selection.StageUnavailable},
		"file full":      {file: unix.EDQUOT, want: selection.DiskFull},
		"name taken":     {file: unix.EEXIST, want: selection.StageUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			s := New()
			mkdirat, openat := s.system.mkdirat, s.system.openat
			s.system.mkdirat = func(fd int, name string, mode uint32) error {
				if row.folder != nil {
					return row.folder
				}
				return mkdirat(fd, name, mode)
			}
			s.system.openat = func(fd int, name string, flags int, mode uint32) (int, error) {
				if row.file != nil {
					return -1, row.file
				}
				return openat(fd, name, flags, mode)
			}
			_, err := s.Create(privateRoot(t))
			expect(t, err, row.want, false)
		})
	}
}
