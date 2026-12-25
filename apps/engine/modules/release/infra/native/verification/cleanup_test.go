//go:build unix

package verification

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
)

// noZone leaves TZ unset, as the leases of the table say.
func noZone(t *testing.T) {
	t.Helper()
	t.Setenv("TZ", "")
	if err := os.Unsetenv("TZ"); err != nil {
		t.Fatal(err)
	}
}

func mode(t *testing.T, text string) os.FileMode {
	t.Helper()
	bits, err := strconv.ParseUint(text, 8, 32)
	if err != nil {
		t.Fatal(err)
	}
	return os.FileMode(bits)
}

func TestCleanupsDoWhatTheDesktopDoes(t *testing.T) {
	noZone(t)
	all := cases(t)
	for _, row := range all.Cleanups {
		t.Run(row.Name, func(t *testing.T) {
			b := newBench(t, []byte("archive"), "", "")
			b.now = func() time.Time { return time.UnixMilli(all.Now) }
			b.observe = func(_ context.Context, pid int64) (client.ProcessObservation, error) {
				switch start := row.Processes[strconv.FormatInt(pid, 10)]; start {
				case "":
					return client.ProcessObservation{Presence: client.ProcessAbsent}, nil
				case "failed":
					return client.ProcessObservation{}, errors.New("ps unavailable")
				default:
					return client.ProcessObservation{Presence: client.ProcessPresent, Start: start}, nil
				}
			}
			for _, entry := range row.Entries {
				directory := filepath.Join(b.root, entry.At)
				real := directory
				if entry.Link {
					real = filepath.Join(filepath.Dir(b.root), "elsewhere")
				}
				if err := os.MkdirAll(real, 0o700); err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(real, "Farol.app/Contents/part"), []byte("part"))
				if entry.Lease != nil {
					write(t, filepath.Join(real, lease.File), []byte(strings.ReplaceAll(*entry.Lease, "<root>", b.root)))
				}
				at := time.UnixMilli(all.Now).Add(-time.Duration(entry.Hours) * time.Hour)
				if err := os.Chtimes(real, at, at); err != nil {
					t.Fatal(err)
				}
				if entry.Mode != "" {
					if err := os.Chmod(real, mode(t, entry.Mode)); err != nil {
						t.Fatal(err)
					}
				}
				if entry.Link {
					if err := os.Symlink(real, directory); err != nil {
						t.Fatal(err)
					}
				}
			}
			for name, bits := range row.Folders {
				if err := os.Chmod(filepath.Join(b.root, name), mode(t, bits)); err != nil {
					t.Fatal(err)
				}
			}
			if row.Absent {
				if err := os.RemoveAll(b.root); err != nil {
					t.Fatal(err)
				}
			}
			report := b.Cleanup(t.Context(), b.root)
			named := func(path string) string {
				name, err := filepath.Rel(b.root, path)
				if err != nil {
					t.Fatal(err)
				}
				return name
			}
			var reclaimed, unscanned []string
			for _, path := range report.Reclaimed {
				reclaimed = append(reclaimed, named(path))
			}
			for _, path := range report.Unscanned {
				unscanned = append(unscanned, named(path))
			}
			var kept [][2]string
			for _, each := range report.Kept {
				kept = append(kept, [2]string{named(each.Entry), string(each.Cause)})
			}
			slices.Sort(reclaimed)
			slices.SortFunc(kept, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
			if !slices.Equal(reclaimed, row.Reclaimed) || !slices.Equal(kept, row.Kept) || !slices.Equal(unscanned, row.Unscanned) ||
				report.Complete() != row.Complete || report.Incomplete() != row.Incomplete {
				t.Errorf("%+v, want %+v", report, row)
			}
			for _, entry := range row.Entries {
				_, err := os.Stat(filepath.Join(b.root, entry.At, "Farol.app/Contents/part"))
				if gone := errors.Is(err, os.ErrNotExist); gone != slices.Contains(row.Reclaimed, entry.At) {
					t.Errorf("%s: %v", entry.At, err)
				}
			}
		})
	}
}

// ended makes an extraction whose processes have all ended, with a file in it.
func (b *bench) ended(t *testing.T, parent, name string) string {
	t.Helper()
	all := cases(t)
	b.now = func() time.Time { return time.UnixMilli(all.Now) }
	b.observe = func(context.Context, int64) (client.ProcessObservation, error) {
		return client.ProcessObservation{Presence: client.ProcessAbsent}, nil
	}
	path := filepath.Join(parent, lease.Prefix+name)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(path, "part"), []byte("part"))
	write(t, filepath.Join(path, lease.File), []byte(strings.ReplaceAll(all.Leases[0].Text, "<root>", b.root)))
	return path
}

func TestAFailedRemovalKeepsTheLease(t *testing.T) {
	noZone(t)
	b := newBench(t, []byte("archive"), "", "")
	path := b.ended(t, b.root, "a")
	other := b.ended(t, b.root, "b")
	b.system.remove = func(root *os.Root, name string) error {
		if root.Name() == path && name == "part" {
			return unix.EIO
		}
		return root.RemoveAll(name)
	}
	report := b.Cleanup(t.Context(), b.root)
	if !slices.Equal(report.Reclaimed, []string{other}) || !slices.Equal(report.Kept, []lease.Kept{{Entry: path, Cause: lease.NotRemoved}}) ||
		!slices.Equal(report.Faults, []lease.Fault{{Entry: path, Error: "EIO"}}) || !report.Incomplete() {
		t.Fatalf("%+v", report)
	}
	if _, err := os.Stat(filepath.Join(path, lease.File)); err != nil {
		t.Fatal(err)
	}
}

func TestAFolderThatIsExchangedIsAbandoned(t *testing.T) {
	noZone(t)
	exchange := func(t *testing.T, path string) {
		if err := os.Rename(path, path+".old"); err != nil {
			t.Error(err)
		}
		write(t, filepath.Join(path, "part"), []byte("foreign"))
		if err := os.Chmod(path, 0o700); err != nil {
			t.Error(err)
		}
	}
	foreign := func(t *testing.T, path string) {
		if data, err := os.ReadFile(filepath.Join(path, "part")); err != nil || string(data) != "foreign" {
			t.Errorf("the other folder holds %q, %v", data, err)
		}
	}
	t.Run("after it was found", func(t *testing.T) {
		b := newBench(t, []byte("archive"), "", "")
		parent := filepath.Join(b.root, "download-"+strings.Repeat("ab", 16))
		path := b.ended(t, parent, "a")
		b.discovered = func(found string) {
			if found == parent {
				exchange(t, parent)
			}
		}
		report := b.Cleanup(t.Context(), b.root)
		if len(report.Reclaimed) != 0 || !slices.Equal(report.Unscanned, []string{parent}) || len(report.Scanned) != 1 || !report.Incomplete() {
			t.Fatalf("%+v", report)
		}
		foreign(t, parent)
		if _, err := os.Stat(filepath.Join(parent+".old", filepath.Base(path), "part")); err != nil {
			t.Error(err)
		}
	})
	t.Run("while it is removed", func(t *testing.T) {
		b := newBench(t, []byte("archive"), "", "")
		path := b.ended(t, b.root, "a")
		b.system.remove = func(root *os.Root, name string) error {
			if name == "part" {
				exchange(t, path)
			}
			return root.RemoveAll(name)
		}
		report := b.Cleanup(t.Context(), b.root)
		if len(report.Reclaimed) != 0 || !slices.Equal(report.Unscanned, []string{b.root}) {
			t.Fatalf("%+v", report)
		}
		foreign(t, path)
		if _, err := os.Stat(filepath.Join(path+".old", lease.File)); err != nil {
			t.Error(err)
		}
	})
}

func TestACleanupThatDoesNotSeeAllSaysSo(t *testing.T) {
	noZone(t)
	for name, row := range map[string]struct {
		change func(*bench)
		fault  string
		gone   bool
	}{
		"the folder cannot be read": {func(b *bench) {
			b.system.list = func(*os.File, int) ([]string, error) { return nil, unix.EIO }
		}, "EIO", false},
		"too many entries": {func(b *bench) {
			b.system.list = func(*os.File, int) ([]string, error) { return make([]string, scanLimit+1), nil }
		}, errTooMany.Error(), false},
		"a removal that is not durable": {func(b *bench) {
			b.system.sync = func(*os.File) error { return unix.EIO }
		}, "EIO", true},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, []byte("archive"), "", "")
			path := b.ended(t, b.root, "a")
			row.change(b)
			report := b.Cleanup(t.Context(), b.root)
			if !slices.Equal(report.Unscanned, []string{b.root}) || len(report.Scanned) != 0 || !slices.Equal(report.Faults, []lease.Fault{{Entry: b.root, Error: row.fault}}) || !report.Incomplete() {
				t.Fatalf("%+v", report)
			}
			if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) != row.gone {
				t.Error(err)
			}
		})
	}
	b := newBench(t, []byte("archive"), "", "")
	b.system.list = func(*os.File, int) ([]string, error) { return nil, io.EOF }
	if report := b.Cleanup(t.Context(), b.root); !report.Complete() || len(report.Scanned) != 1 {
		t.Fatalf("an empty folder: %+v", report)
	}
}
