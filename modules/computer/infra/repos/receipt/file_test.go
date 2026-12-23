package receipt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	path := filepath.Join(root, name)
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
		"readable by others": {held, 0o644, errUnsafe},
		"not a receipt":      {`{"schema":1}`, 0o600, errInvalid},
		"too large":          {held + strings.Repeat(" ", bound), 0o600, errInvalid},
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
	if _, err := file.Remove(ctx, "parent", effect); !errors.Is(err, errIdentity) {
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
	if _, err := Open("launch"); !errors.Is(err, errRoot) {
		t.Error("a relative folder", err)
	}
}

func TestARemovalThatDoesNotHappenIsNotCertified(t *testing.T) {
	ctx := context.Background()
	file, _ := folder(t, held, 0o600)
	file.remove = func(string) error { return nil }
	if removal, err := file.Remove(ctx, parent, effect); !errors.Is(err, errUnconfirmed) || removal.EffectID != "" {
		t.Fatal(removal, err)
	}
	refused := errors.New("refused")
	file.remove = func(string) error { return refused }
	if _, err := file.Remove(ctx, parent, effect); !errors.Is(err, refused) {
		t.Fatal(err)
	}
}
