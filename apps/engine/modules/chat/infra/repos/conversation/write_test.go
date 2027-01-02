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
func failing(t *testing.T, r *Repo) []struct {
	name   string
	answer string
	kept   bool
	inject func()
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
		name   string
		answer string
		kept   bool
		inject func()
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
				return os.Rename(records(r), records(r)+"-moved")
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
			if r.SaveConversation(ctx, before) != "written" {
				t.Fatal("no earlier record")
			}
			for _, each := range failing(t, r) {
				if each.name == tc.name {
					each.inject()
				}
			}
			if answer := r.SaveConversation(ctx, after); string(answer) != tc.answer {
				t.Fatal(answer)
			}
			root := records(r)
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
		if answer := r.SaveConversation(stopped, record); answer != "refused" {
			t.Fatal(answer)
		}
		if _, err := os.Lstat(r.state); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	})
	t.Run("not a record", func(t *testing.T) {
		r := opened(t)
		broken := record
		broken.OperationID = "x"
		if answer := r.SaveConversation(context.Background(), broken); answer != "refused" || content(t, r) != "" {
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
			if err := os.MkdirAll(records(r), 0o700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(records(r), name)
			if err := tc.make(target); err != nil {
				t.Fatal(err)
			}
			was, err := os.Lstat(target)
			if err != nil {
				t.Fatal(err)
			}
			if answer := r.SaveConversation(context.Background(), record); answer != "refused" {
				t.Fatal(answer)
			}
			if answer := r.DeleteConversation(context.Background()); answer != "refused" {
				t.Fatal(answer)
			}
			is, err := os.Lstat(target)
			if err != nil || !os.SameFile(was, is) || !slices.Equal(names(t, records(r)), []string{name}) {
				t.Fatal("the entry changed", err, names(t, records(r)))
			}
		})
	}
}

// foreign puts an entry that this process did not make under the name.
func foreign(t *testing.T, r *Repo, name string) {
	t.Helper()
	target := filepath.Join(records(r), name)
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("not ours"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The temporary name proves something only while it still holds the staged file,
// and another file under it is never removed.
func TestSaveLeavesAForeignTemporaryEntry(t *testing.T) {
	ctx := context.Background()
	before, after := made(t, "https://chatgpt.com/c/before00"), made(t, "https://chatgpt.com/c/after000")
	for _, tc := range []struct {
		name   string
		answer string
		inject func(r *Repo, temporary *string)
	}{
		{"after a failed rename", "unproven", func(r *Repo, temporary *string) {
			r.system.renameat = func(_ int, from string, _ int, _ string) error {
				*temporary = from
				foreign(t, r, from)
				return errInjected
			}
		}},
		{"after a failed write", "refused", func(r *Repo, temporary *string) {
			r.system.write = func(file *os.File, _ []byte) (int, error) {
				*temporary = file.Name()
				foreign(t, r, file.Name())
				return 0, errInjected
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := opened(t)
			if r.SaveConversation(ctx, before) != "written" {
				t.Fatal("no earlier record")
			}
			temporary := ""
			tc.inject(r, &temporary)
			if answer := r.SaveConversation(ctx, after); string(answer) != tc.answer {
				t.Fatal(answer)
			}
			left, err := os.ReadFile(filepath.Join(records(r), temporary))
			if err != nil || string(left) != "not ours" || content(t, r) != string(encode(before)) {
				t.Fatalf("%q %v", left, err)
			}
		})
	}
}
