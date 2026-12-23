//go:build darwin || linux

package conversation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

var errInjected = errors.New("injected")

// failing is every way one change can fail, each with the only answer it may
// give. kept says that the earlier record is still the saved one.
func failing(t *testing.T, r *Repository) []struct {
	name, answer string
	kept         bool
	inject       func()
} {
	real := native()
	syncing := func(folder bool) func() {
		return func() {
			r.system.sync = func(file *os.File) error {
				info, err := file.Stat()
				if err != nil {
					t.Fatal(err)
				}
				if info.IsDir() == folder {
					return errInjected
				}
				return real.sync(file)
			}
		}
	}
	return []struct {
		name, answer string
		kept         bool
		inject       func()
	}{
		{"temporary file not created", "refused", true, func() {
			r.system.openat = func(int, string, int, uint32) (int, error) { return -1, errInjected }
		}},
		{"write", "refused", true, func() {
			r.system.write = func(*os.File, []byte) (int, error) { return 0, errInjected }
		}},
		{"file sync", "refused", true, syncing(false)},
		{"close", "refused", true, func() {
			r.system.close = func(file *os.File) error { return errors.Join(file.Close(), errInjected) }
		}},
		{"rename that did nothing", "refused", true, func() {
			r.system.renameat = func(int, string, int, string) error { return errInjected }
		}},
		{"rename that reports a failure after the move", "unproven", false, func() {
			r.system.renameat = func(from int, a string, to int, b string) error {
				return errors.Join(real.renameat(from, a, to, b), errInjected)
			}
		}},
		{"directory sync", "unproven", false, syncing(true)},
		{"directory moved away", "unproven", false, func() {
			r.system.renameat = func(from int, a string, to int, b string) error {
				if err := real.renameat(from, a, to, b); err != nil {
					return err
				}
				return os.Rename(r.root, r.root+"-moved")
			}
		}},
	}
}

func TestSaveNeverCallsAnUnprovenWriteRefused(t *testing.T) {
	ctx := context.Background()
	before, after := made(t, "https://chatgpt.com/c/before00"), made(t, "https://chatgpt.com/c/after000")
	for _, tc := range failing(t, opened(t)) {
		t.Run(tc.name, func(t *testing.T) {
			r := opened(t)
			if r.Save(ctx, before) != "written" {
				t.Fatal("no earlier record")
			}
			for _, each := range failing(t, r) {
				if each.name == tc.name {
					each.inject()
				}
			}
			if answer := r.Save(ctx, after); string(answer) != tc.answer {
				t.Fatal(answer)
			}
			root := r.root
			if tc.name == "directory moved away" {
				root += "-moved"
			}
			raw, err := os.ReadFile(filepath.Join(root, name))
			want := after
			if tc.kept {
				want = before
			}
			if err != nil || string(raw) != string(encode(want)) {
				t.Fatalf("%s %v", raw, err)
			}
			// No temporary file is left beside the record.
			if found := names(t, root); !slices.Equal(found, []string{name}) {
				t.Fatal(found)
			}
		})
	}
}

func TestSaveRefusesWithoutTouching(t *testing.T) {
	record := made(t, "https://chatgpt.com/c/12345678")
	stopped, stop := context.WithCancel(context.Background())
	stop()
	t.Run("cancelled", func(t *testing.T) {
		r := opened(t)
		if answer := r.Save(stopped, record); answer != "refused" {
			t.Fatal(answer)
		}
		if _, err := os.Lstat(r.root); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	})
	t.Run("not a record", func(t *testing.T) {
		r := opened(t)
		broken := record
		broken.OperationID = "x"
		if answer := r.Save(context.Background(), broken); answer != "refused" || content(t, r) != "" {
			t.Fatal(answer)
		}
	})
	for _, tc := range []struct {
		name string
		make func(target string) error
	}{
		{"a link", func(target string) error { return os.Symlink("elsewhere", target) }},
		{"a pipe", func(target string) error { return unix.Mkfifo(target, 0o600) }},
		{"readable by others", func(target string) error {
			return errors.Join(os.WriteFile(target, []byte("kept"), 0o600), os.Chmod(target, 0o604))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := opened(t)
			if err := os.MkdirAll(r.root, 0o700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(r.root, name)
			if err := tc.make(target); err != nil {
				t.Fatal(err)
			}
			was, err := os.Lstat(target)
			if err != nil {
				t.Fatal(err)
			}
			if answer := r.Save(context.Background(), record); answer != "refused" {
				t.Fatal(answer)
			}
			if answer := r.Clear(context.Background()); answer != "refused" {
				t.Fatal(answer)
			}
			is, err := os.Lstat(target)
			if err != nil || !os.SameFile(was, is) || !slices.Equal(names(t, r.root), []string{name}) {
				t.Fatal("the entry changed", err, names(t, r.root))
			}
		})
	}
}
