//go:build darwin || linux

package staging

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

const (
	operationID = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	otherID     = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"
)

var ctx = context.Background()

// scene is a state directory and a folder of files the owner could pick.
func scene(t *testing.T) (*Repository, string, func(name, content string) string) {
	t.Helper()
	state, picked := t.TempDir(), t.TempDir()
	r, err := New(state)
	if err != nil {
		t.Fatal(err)
	}
	return r, filepath.Join(state, "attachment-staging"), func(name, content string) string {
		path := filepath.Join(picked, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func absent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(path, "is there", err)
	}
}

func TestAStateDirectoryMustBeClean(t *testing.T) {
	for _, state := range []string{"", "relative", "/a/b/"} {
		if _, err := New(state); err != ErrDirectory {
			t.Error(state, err)
		}
	}
}

func TestTheExactBytesAreCopiedPrivately(t *testing.T) {
	r, root, pick := scene(t)
	image, note := "\x89PNG\r\n\x1a\nimage", "private note"
	files, err := r.Stage(ctx, operationID, []string{pick("a.png", image), pick("b.txt", note)})
	if err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(root, operationID)
	want := []task.File{
		{Name: "a.png", MIME: "image/png", Bytes: int64(len(image)), SHA256: digest.Of([]byte(image)), Path: filepath.Join(own, "a.png")},
		{Name: "b.txt", MIME: "text/plain", Bytes: int64(len(note)), SHA256: digest.Of([]byte(note)), Path: filepath.Join(own, "b.txt")},
	}
	if len(files) != 2 || files[0] != want[0] || files[1] != want[1] {
		t.Fatal(files)
	}
	for _, file := range files {
		data, err := os.ReadFile(file.Path)
		if err != nil || digest.Of(data) != file.SHA256 || mode(t, file.Path) != 0o600 {
			t.Fatal(file.Name, err)
		}
	}
	if mode(t, root) != 0o700 || mode(t, own) != 0o700 || r.Verify(ctx, files) != nil {
		t.Fatal("not private")
	}
	// An operation stages once.
	if _, err := r.Stage(ctx, operationID, []string{pick("c.txt", "x")}); err != task.ErrStaging {
		t.Fatal(err)
	}
	if r.Verify(ctx, files) != nil {
		t.Fatal("the first copies were touched")
	}
}

func TestAChangedOrMissingCopyIsRefused(t *testing.T) {
	r, _, pick := scene(t)
	files, err := r.Stage(ctx, operationID, []string{pick("a.txt", "first")})
	if err != nil {
		t.Fatal(err)
	}
	path := files[0].Path
	for _, row := range []struct {
		change func() error
		want   error
	}{
		{func() error { return os.WriteFile(path, []byte("other"), 0o600) }, task.ErrMissing},
		{func() error { return os.WriteFile(path, []byte("longer content"), 0o600) }, task.ErrMissing},
		{func() error { return errors.Join(os.WriteFile(path, []byte("first"), 0o600), os.Chmod(path, 0o640)) }, task.ErrStaging},
		{func() error { return errors.Join(os.Chmod(path, 0o600), os.Link(path, path+".second")) }, task.ErrStaging},
		{func() error { return errors.Join(os.Remove(path), os.Symlink(path+".second", path)) }, task.ErrStaging},
		{func() error { return os.Remove(path) }, task.ErrMissing},
	} {
		if err := row.change(); err != nil {
			t.Fatal(err)
		}
		if err := r.Verify(ctx, files); err != row.want {
			t.Error(err, row.want)
		}
	}
}

func TestSourcesThatAreNotPlainSmallFilesAreRefused(t *testing.T) {
	r, root, pick := scene(t)
	text := pick("a.txt", "x")
	link := filepath.Join(filepath.Dir(text), "link.txt")
	linked := pick("linked.txt", "x")
	oversized := pick("large.txt", "x")
	if err := errors.Join(os.Symlink(text, link), os.Link(linked, linked+".second"), os.Truncate(oversized, task.MaxFileBytes+1)); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		source string
		want   error
	}{
		{link, task.ErrSelection}, {linked, task.ErrSelection}, {filepath.Dir(text), task.ErrSelection},
		{"relative.txt", task.ErrSelection}, {pick("empty.txt", ""), task.ErrSelection},
		{text + ".absent", task.ErrMissing}, {pick("a.bin", "x"), task.ErrType}, {oversized, task.ErrSize},
	} {
		_, err := r.Stage(ctx, operationID, []string{row.source})
		if err != row.want {
			t.Error(row.source, err, row.want)
		}
		if err != nil && strings.Contains(err.Error(), filepath.Base(row.source)) {
			t.Error("the failure names a file")
		}
		absent(t, filepath.Join(root, operationID))
	}
}

func TestTheBudgetLeavesNoPartialOperation(t *testing.T) {
	r, root, pick := scene(t)
	nearly := strings.Repeat("x", task.MaxFileBytes-1)
	same := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(same, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		paths []string
		want  error
	}{
		{[]string{pick("a.txt", "x"), same}, task.ErrSelection},
		{[]string{pick("1.txt", nearly), pick("2.txt", nearly), pick("3.txt", "xxx")}, task.ErrSize},
		{[]string{pick("p.txt", "x"), pick("q.txt", "x"), pick("r.txt", "x"), pick("s.txt", "x"), pick("t.txt", "x")}, task.ErrSelection},
		{nil, task.ErrSelection},
	} {
		if _, err := r.Stage(ctx, operationID, row.paths); err != row.want {
			t.Error(len(row.paths), err)
		}
		absent(t, filepath.Join(root, operationID))
	}
	// A failure leaves the operation free to stage again.
	if _, err := r.Stage(ctx, operationID, []string{pick("z.txt", "x")}); err != nil {
		t.Fatal(err)
	}
}

func TestACopyThatCannotBeRemovedStaysAndKeepsItsOperation(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not stop root")
	}
	r, root, pick := scene(t)
	source := pick("receipt.txt", "receipt")
	files, err := r.Stage(ctx, operationID, []string{source})
	if err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(root, operationID)
	if err := os.Chmod(own, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(own, 0o700) })
	if err := r.Remove(ctx, operationID); err != task.ErrStaging {
		t.Fatal(err)
	}
	// What stayed is whole, and no second staging takes its place.
	if err := r.Verify(ctx, files); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Stage(ctx, operationID, []string{source}); err != task.ErrStaging {
		t.Fatal(err)
	}
	if _, err := r.Stage(ctx, otherID, []string{source}); err != nil {
		t.Fatal(err)
	}
	if err := r.Verify(ctx, files); err != nil {
		t.Fatal(err)
	}
}

// midway is a context that ends before the second file, after running then.
type midway struct {
	context.Context
	asked int
	then  func()
}

func (m *midway) Err() error {
	if m.asked++; m.asked < 2 {
		return nil
	}
	m.then()
	return context.Canceled
}

func TestAFailedCopyThatCannotBeTakenBackSaysSo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not stop root")
	}
	r, root, pick := scene(t)
	own := filepath.Join(root, operationID)
	stops := &midway{Context: ctx, then: func() {
		if err := os.Chmod(own, 0o500); err != nil {
			t.Fatal(err)
		}
	}}
	t.Cleanup(func() { _ = os.Chmod(own, 0o700) })
	files, err := r.Stage(stops, operationID, []string{pick("a.txt", "x"), pick("b.txt", "y")})
	if files != nil || err != task.ErrLeftover {
		t.Fatal(files, err)
	}
	if _, err := os.Lstat(filepath.Join(own, "a.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestRemovalAndSweepTouchOnlyOperations(t *testing.T) {
	r, root, pick := scene(t)
	// Nothing was ever staged: there is nothing to remove, and nothing is made.
	if r.Remove(ctx, operationID) != nil || r.Sweep(ctx) != nil {
		t.Fatal("an absent root failed")
	}
	absent(t, root)
	for _, id := range []string{operationID, otherID} {
		if _, err := r.Stage(ctx, id, []string{pick("a.txt", "x")}); err != nil {
			t.Fatal(err)
		}
	}
	kept := filepath.Join(root, "kept")
	if err := os.Mkdir(kept, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := r.Remove(ctx, "kept"); err != task.ErrStaging {
		t.Fatal(err)
	}
	if err := r.Remove(ctx, operationID); err != nil {
		t.Fatal(err)
	}
	absent(t, filepath.Join(root, operationID))
	if err := r.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	absent(t, filepath.Join(root, otherID))
	if _, err := os.Stat(kept); err != nil {
		t.Fatal(err)
	}
}

func TestARootThatIsALinkIsNotEntered(t *testing.T) {
	r, root, pick := scene(t)
	elsewhere := t.TempDir()
	if err := errors.Join(os.Mkdir(filepath.Join(elsewhere, operationID), 0o700), os.Symlink(elsewhere, root)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Stage(ctx, operationID, []string{pick("a.txt", "x")}); err != task.ErrStaging {
		t.Fatal(err)
	}
	if r.Remove(ctx, operationID) != task.ErrStaging || r.Sweep(ctx) != task.ErrStaging {
		t.Fatal("a link was entered")
	}
	if _, err := os.Stat(filepath.Join(elsewhere, operationID)); err != nil {
		t.Fatal(err)
	}
}
