package receipt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/receipt"
)

const (
	parent = "00000000-0000-4000-8000-000000000001"
	effect = "00000000-0000-4000-8000-000000000004"
)

var held = `{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":0,"participantId":"participant",` +
	`"turnId":"turn","generation":4,"schema":1,"challengeSha256":"` + strings.Repeat("d", 64) + `","callIdSha256":"` +
	strings.Repeat("c", 64) + `","workspaceId":"work","operation":"workspace.list","entryCount":2,"truncated":false,` +
	`"recordedAt":"2026-10-04T09:00:00.000Z"}`

func folder(t *testing.T, text string, mode os.FileMode) (*File, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(root, "launch")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, domain.Name)
	if text != "" {
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	file, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return file, path
}

func TestTheReceiptIsRemovedAndReadBackAbsent(t *testing.T) {
	ctx := context.Background()
	file, path := folder(t, held, 0o600)
	removal, err := file.Remove(ctx, parent, effect)
	if err != nil || removal.ParentOperationID != parent || removal.EffectID != effect || len(removal.Prior) != 64 ||
		removal.RootDevice == "" || removal.RootInode == "" {
		t.Fatal(removal, err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the receipt is left", err)
	}
	// Where none is, that is what is certified.
	again, err := file.Remove(ctx, parent, effect)
	if err != nil || again.Prior != "" || again.RootInode != removal.RootInode {
		t.Fatal(again, err)
	}
}

func TestAMissingLaunchFolderIsMadePrivate(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(root, "missing", "launch")
	file, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Remove(context.Background(), parent, effect); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(root); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal(info, err)
	}
}

func TestWhatCannotBeCertifiedIsLeftAlone(t *testing.T) {
	ctx := context.Background()
	for label, row := range map[string]struct {
		text string
		mode os.FileMode
		want error
	}{
		"readable by others": {held, 0o644, domain.ErrUnsafe},
		"not a receipt":      {`{"schema":1}`, 0o600, domain.ErrInvalid},
		"too large":          {held + strings.Repeat(" ", domain.Limit), 0o600, domain.ErrInvalid},
	} {
		file, path := folder(t, row.text, row.mode)
		if _, err := file.Remove(ctx, parent, effect); !errors.Is(err, row.want) {
			t.Error(label, err)
		}
		if _, err := os.Lstat(path); err != nil {
			t.Error(label, "removed", err)
		}
	}
	file, path := folder(t, held, 0o600)
	if _, err := file.Remove(ctx, "parent", effect); !errors.Is(err, domain.ErrCleanup) {
		t.Error("an identity that is none", err)
	}
	if err := os.Symlink(path, filepath.Join(filepath.Dir(path), "other")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(filepath.Dir(path), "other"), path); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Remove(ctx, parent, effect); err == nil {
		t.Error("a link was followed")
	}
	if _, err := Open("launch"); !errors.Is(err, domain.ErrRoot) {
		t.Error("a relative folder", err)
	}
}

func TestARemovalThatDoesNotHappenIsNotCertified(t *testing.T) {
	ctx := context.Background()
	file, _ := folder(t, held, 0o600)
	file.unlink = func(int, string) error { return nil }
	if removal, err := file.Remove(ctx, parent, effect); !errors.Is(err, domain.ErrMoved) || removal.EffectID != "" {
		t.Fatal(removal, err)
	}
	refused := errors.New("refused")
	file.unlink = func(int, string) error { return refused }
	if _, err := file.Remove(ctx, parent, effect); !errors.Is(err, refused) {
		t.Fatal(err)
	}
}

// A folder put in the place of the held one keeps its receipt, and the removal
// is not certified.
func TestAReplacedFolderKeepsItsReceipt(t *testing.T) {
	file, path := folder(t, held, 0o600)
	root, unlink := filepath.Dir(path), file.unlink
	file.unlink = func(descriptor int, target string) error {
		for _, err := range []error{
			os.Rename(root, root+".old"), os.Mkdir(root, 0o700), os.WriteFile(path, []byte(held), 0o600),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		return unlink(descriptor, target)
	}
	removal, err := file.Remove(context.Background(), parent, effect)
	if !errors.Is(err, domain.ErrMoved) || removal.EffectID != "" {
		t.Fatal(removal, err)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatal("the other receipt was removed", err)
	}
}

// Only the receipt that was read is removed.
func TestAReceiptPutInPlaceOfTheReadOneIsKept(t *testing.T) {
	file, path := folder(t, held, 0o600)
	folder, err := os.Open(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()
	read, _, err := opened(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	other := path + ".other"
	if err := os.WriteFile(other, []byte(held), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, path); err != nil {
		t.Fatal(err)
	}
	for label, given := range map[string]*os.File{"another file": read, "one that was not read": nil} {
		if _, err := file.clear(folder, given); !errors.Is(err, domain.ErrMoved) {
			t.Error(label, err)
		}
		if _, err := os.Lstat(path); err != nil {
			t.Error(label, "removed", err)
		}
	}
}

func TestAFailingCloseFailsTheRemoval(t *testing.T) {
	refused := errors.New("close refused")
	for _, directory := range []bool{true, false} {
		file, _ := folder(t, held, 0o600)
		file.close = func(closed *os.File) error {
			info, err := closed.Stat()
			if err != nil {
				t.Fatal(err)
			}
			if err := closed.Close(); err != nil {
				t.Fatal(err)
			}
			if info.IsDir() == directory {
				return refused
			}
			return nil
		}
		removal, err := file.Remove(context.Background(), parent, effect)
		if !errors.Is(err, refused) || removal.EffectID != "" {
			t.Error("folder", directory, removal, err)
		}
	}
}

func TestAStartClearsWhatTheReceiptReadsAs(t *testing.T) {
	ctx := context.Background()
	for name, text := range map[string]string{"a receipt": held, "no receipt at all": "not one", "none": ""} {
		file, path := folder(t, text, 0o600)
		if err := file.Clear(ctx); err != nil {
			t.Fatal(name, err)
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(name, "left", err)
		}
	}
	// The launch folder is made private where a start comes first.
	root := filepath.Join(t.TempDir(), "profile", "launch")
	file, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(root); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal(info, err)
	}
}

func TestAStartLeavesWhatItMayNotRemove(t *testing.T) {
	ctx := context.Background()
	shared, path := folder(t, held, 0o644)
	if err := shared.Clear(ctx); !errors.Is(err, domain.ErrUnsafe) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatal("a file others can read was removed", err)
	}
	linked, link := folder(t, "", 0o600)
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte(held), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := linked.Clear(ctx); !errors.Is(err, domain.ErrUnsafe) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatal("the link was removed", err)
	}
	lost := errors.New("lost")
	refusing, kept := folder(t, held, 0o600)
	refusing.unlink = func(int, string) error { return lost }
	if err := refusing.Clear(ctx); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(kept); err != nil {
		t.Fatal(err)
	}
	closing, _ := folder(t, held, 0o600)
	closing.close = func(file *os.File) error { return errors.Join(file.Close(), lost) }
	if err := closing.Clear(ctx); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	blocked, err := Open(filepath.Join(target, "launch"))
	if err != nil {
		t.Fatal(err)
	}
	if err := blocked.Clear(ctx); err == nil {
		t.Fatal("a folder that cannot be made")
	}
}
