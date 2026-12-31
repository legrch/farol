//go:build darwin || linux

package staging

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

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
