//go:build unix

package stage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

const retainedName = "12345678-1234-4234-8234-123456789abc.zip"

// retained is a file that an earlier process kept.
func retained(t *testing.T, text string) (root, handle string) {
	t.Helper()
	root = privateRoot(t)
	handle = filepath.Join(root, folder, retainedName)
	if err := os.Mkdir(filepath.Dir(handle), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(handle, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, handle
}

func TestReclaimEmptiesExactlyTheArchive(t *testing.T) {
	root, handle := retained(t, content)
	// The second time it was given up already, and nothing is written.
	for range 2 {
		if err := New().Reclaim(root, handle, archiveOf(content)); err != nil {
			t.Fatal(err)
		}
		holdsText(t, handle, "")
	}
	s := New()
	s.system.truncate = func(int, int64) error { t.Error("wrote to an empty file"); return nil }
	if err := s.Reclaim(root, handle, archiveOf(content)); err != nil {
		t.Error(err)
	}
}

func TestReclaimRefusesAnyOtherArchive(t *testing.T) {
	root, handle := retained(t, content)
	folderPath := filepath.Dir(handle)
	for name, row := range map[string]struct {
		handle string
		want   download.Archive
	}{
		"another digest":  {handle, archiveOf(strings.ToUpper(content))},
		"another size":    {handle, archiveOf(content + ".")},
		"no archive":      {handle, download.Archive{}},
		"not there":       {filepath.Join(folderPath, "12345678-1234-4234-8234-123456789abd.zip"), archiveOf(content)},
		"another folder":  {filepath.Join(root, retainedName), archiveOf(content)},
		"another form":    {filepath.Join(folderPath, "12345678-1234-1234-8234-123456789abc.zip"), archiveOf(content)},
		"an unclean path": {folderPath + "/../" + folder + "/" + retainedName, archiveOf(content)},
		"a relative path": {folder + "/" + retainedName, archiveOf(content)},
	} {
		t.Run(name, func(t *testing.T) {
			expect(t, New().Reclaim(root, row.handle, row.want), selection.PackageMismatch, false)
			holdsText(t, handle, content)
		})
	}
}

func TestReclaimRefusesAFileThatIsNotThisUsersAlone(t *testing.T) {
	for name, change := range map[string]func(root, path string) error{
		"shared": func(_, path string) error { return os.Chmod(path, 0o644) },
		"linked": func(root, path string) error { return os.Link(path, filepath.Join(root, "second")) },
		"a link": func(root, path string) error {
			outside := filepath.Join(root, "outside")
			if err := os.Rename(path, outside); err != nil {
				return err
			}
			return os.Symlink(outside, path)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, handle := retained(t, content)
			if err := change(root, handle); err != nil {
				t.Fatal(err)
			}
			expect(t, New().Reclaim(root, handle, archiveOf(content)), selection.PackageMismatch, false)
			holdsText(t, handle, content)
		})
	}
}

func TestReclaimIsUnknownWhenItCannotTell(t *testing.T) {
	// The new file is made while the old one exists, so it is never its inode.
	replace := func(t *testing.T, handle string) {
		if err := os.WriteFile(handle+".new", []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(handle+".new", handle); err != nil {
			t.Fatal(err)
		}
	}
	for name, row := range map[string]struct {
		left  string
		fault func(*testing.T, *system, string)
	}{
		"replaced before it was opened": {content, func(t *testing.T, s *system, handle string) {
			openat := s.openat
			s.openat = func(fd int, name string, flags int, mode uint32) (int, error) {
				replace(t, handle)
				return openat(fd, name, flags, mode)
			}
		}},
		"replaced while it was read": {content, func(t *testing.T, s *system, handle string) {
			read := s.read
			s.read = func(fd int, p []byte, at int64) (int, error) {
				replace(t, handle)
				return read(fd, p, at)
			}
		}},
		"read short": {content, func(_ *testing.T, s *system, _ string) {
			s.read = func(int, []byte, int64) (int, error) { return 0, nil }
		}},
		"not opened": {content, func(_ *testing.T, s *system, _ string) {
			s.openat = func(int, string, int, uint32) (int, error) { return -1, unix.EACCES }
		}},
		"not emptied": {content, func(_ *testing.T, s *system, _ string) {
			s.truncate = func(int, int64) error { return unix.EIO }
		}},
		"not durable": {"", func(_ *testing.T, s *system, _ string) {
			s.sync = func(*os.File) error { return unix.EIO }
		}},
		"not closed": {"", func(_ *testing.T, s *system, _ string) {
			s.close = func(file *os.File) error { _ = file.Close(); return unix.EIO }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			root, handle := retained(t, content)
			s := New()
			row.fault(t, &s.system, handle)
			expect(t, s.Reclaim(root, handle, archiveOf(content)), selection.Interrupted, true)
			holdsText(t, handle, row.left)
		})
	}
	root, handle := retained(t, content)
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	expect(t, New().Reclaim(root, handle, archiveOf(content)), selection.Interrupted, true)
}

func TestOpenContextKeepsRetainedArchive(t *testing.T) {
	for _, name := range []string{"nil", "already canceled", "during read", "interrupted read", "active"} {
		t.Run(name, func(t *testing.T) {
			root, handle := retained(t, content)
			want := archiveOf(content)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s := New()
			switch name {
			case "nil":
				ctx = nil
			case "already canceled":
				cancel()
			}
			if ctx == nil || ctx.Err() != nil {
				s.system.openat = func(int, string, int, uint32) (int, error) {
					t.Error("opened archive without an active context")
					return -1, unix.EIO
				}
			}
			read := s.system.read
			reads := 0
			s.system.read = func(fd int, p []byte, at int64) (int, error) {
				reads++
				if name == "interrupted read" {
					if reads > 1 {
						t.Fatal("retried interrupted read after cancellation")
					}
					cancel()
					return -1, unix.EINTR
				}
				if name == "during read" {
					if at != 0 {
						t.Fatal("continued reading after cancellation")
					}
					cancel()
					p = p[:1]
				}
				return read(fd, p, at)
			}
			held, err := s.OpenContext(ctx, root, handle, want)
			if held != nil {
				defer held.Close()
			}
			if name == "active" {
				if err != nil || held == nil || held.Path() != handle || held.Archive() != want || !held.Unchanged() {
					t.Fatalf("open: %v, %v", held, err)
				}
			} else {
				expect(t, err, selection.Interrupted, true)
				if held != nil {
					t.Error("returned an archive after cancellation")
				}
			}
			if name == "interrupted read" && reads != 1 {
				t.Fatalf("read count = %d, want 1", reads)
			}
			holdsText(t, handle, content)
			if info, err := os.Lstat(handle); err != nil || info.Mode() != 0o600 {
				t.Fatalf("retained archive: %v, %v", info, err)
			}
		})
	}
}

func TestOpenHoldsExactlyTheKeptArchive(t *testing.T) {
	root := privateRoot(t)
	file, err := New().Create(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("archive")); err != nil {
		t.Fatal(err)
	}
	want := file.Got()
	handle, err := file.Keep()
	if err != nil {
		t.Fatal(err)
	}
	held, err := New().Open(root, handle, want)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if held.Path() != handle || held.Archive() != want || !held.Unchanged() {
		t.Fatalf("%s %+v", held.Path(), held.Archive())
	}
	held.Close()
	pin, err := New().Repin(t.Context(), root, held)
	if err != nil || !pin.Unchanged() {
		t.Fatalf("repin: %v", err)
	}
	defer pin.Close()
	// Another file with the same bytes under the name is not the held one.
	if err := os.Rename(handle, handle+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(handle, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if again, err := New().Repin(t.Context(), root, held); err == nil {
		again.Close()
		t.Fatal("repinned replacement")
	}
	if pin.Unchanged() {
		t.Fatal("a file that took the name passes for the held one")
	}
	other := want
	other.Size++
	_, err = New().Open(root, handle, other)
	expect(t, err, selection.PackageMismatch, false)
	other = want
	other.SHA256 = "0" + want.SHA256[1:]
	if other == want {
		other.SHA256 = "1" + want.SHA256[1:]
	}
	_, err = New().Open(root, handle, other)
	expect(t, err, selection.PackageMismatch, false)
	if data, err := os.ReadFile(handle); err != nil || string(data) != "archive" {
		t.Fatalf("a refused file holds %q, %v", data, err)
	}
}
