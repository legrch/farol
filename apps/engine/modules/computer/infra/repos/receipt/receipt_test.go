//go:build darwin || linux

package receipt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/receipt"
)

func text() string {
	sha := strings.Repeat("a", 64)
	return `{"ownerId":"o","sessionId":"s","taskId":"t","taskEpoch":7.0,"participantId":"p","turnId":"u","generation":7,` +
		`"schema":1,"challengeSha256":"` + sha + `","callIdSha256":"` + sha + `","workspaceId":"w","operation":"workspace.list",` +
		`"entryCount":2,"truncated":true,"recordedAt":"2026-12-01T10:00:00.000Z"}`
}

func TestOpenTakesAnAbsoluteRoot(t *testing.T) {
	for _, root := range []string{"", "relative", "/a\x00b"} {
		if _, err := Open(root); !errors.Is(err, domain.ErrRoot) {
			t.Errorf("%q: %v", root, err)
		}
	}
}

func TestReadIsStrict(t *testing.T) {
	file, path := folder(t, text(), 0o600)
	value, err := file.Read()
	if err != nil || value.TaskEpoch != 7 || !value.Truncated || value.EntryCount != 2 {
		t.Fatal(value, err)
	}
	for name, spoiled := range map[string]string{
		"not json":     text()[:20],
		"not object":   "[]",
		"other case":   strings.Replace(text(), "ownerId", "OwnerId", 1),
		"extra":        strings.Replace(text(), "{", `{"x":1,`, 1),
		"text number":  strings.Replace(text(), `:7,"schema"`, `:"7","schema"`, 1),
		"fraction":     strings.Replace(text(), `:7,"schema"`, `:7.5,"schema"`, 1),
		"unsafe":       strings.Replace(text(), `:7,"schema"`, `:9007199254740992,"schema"`, 1),
		"not boolean":  strings.Replace(text(), "true", "1", 1),
		"not a string": strings.Replace(text(), `"o"`, "1", 1),
		"trailing":     text() + "{}",
		"empty":        "",
	} {
		if err := os.WriteFile(path, []byte(spoiled), 0o600); err != nil {
			t.Fatal(err)
		}
		if value, err := file.Read(); value != nil || !errors.Is(err, domain.ErrInvalid) || failure.Of(err) != failure.Refused {
			t.Error(name, value, err)
		}
	}
}

func TestReadCreatesAndRepairsNothing(t *testing.T) {
	file, path := folder(t, "", 0o600)
	root := filepath.Dir(path)
	absent, err := Open(filepath.Join(root, "absent"))
	if err != nil {
		t.Fatal(err)
	}
	if value, err := absent.Read(); value != nil || err != nil {
		t.Fatal(value, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "absent")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("made the root")
	}
	if err := os.Chmod(root, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Read(); !errors.Is(err, domain.ErrUnsafe) {
		t.Fatal(err)
	}
	// A clear narrows its own root.
	if err := file.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(root); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal(info.Mode(), err)
	}
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if value, err := file.Read(); value != nil || !errors.Is(err, domain.ErrUnsafe) {
		t.Fatal("a pipe", value, err)
	}
}

// Before the unlink a failure is refused and the receipt is left; from then on
// nothing short of the whole certificate counts.
func TestAFailureSaysWhetherTheReceiptMayBeGone(t *testing.T) {
	ctx := context.Background()
	lost := errors.New("lost")
	for name, each := range map[string]struct {
		spoil func(*File, string)
		kind  failure.Kind
		left  bool
	}{
		"a folder that is not as made": {func(_ *File, root string) { _ = os.Chmod(root, 0o500) }, failure.Refused, true},
		"not unlinked":                 {func(f *File, _ string) { f.unlink = func(int, string) error { return lost } }, failure.Refused, true},
		"unlink that lies":             {func(f *File, _ string) { f.unlink = func(int, string) error { return nil } }, failure.Unknown, true},
		"not durable":                  {func(f *File, _ string) { f.sync = func(*os.File) error { return lost } }, failure.Unknown, false},
		"not closed": {func(f *File, _ string) {
			f.close = func(file *os.File) error { return errors.Join(file.Close(), lost) }
		}, failure.Unknown, false},
	} {
		file, path := folder(t, held, 0o600)
		root := filepath.Dir(path)
		each.spoil(file, root)
		removal, err := file.Remove(ctx, parent, effect)
		if removal != (journal.Removal{}) || failure.Of(err) != each.kind {
			t.Error(name, removal, err)
		}
		if _, err := os.Lstat(path); (err == nil) != each.left {
			t.Error(name, "left", err)
		}
		_ = os.Chmod(root, 0o700)
	}
}

// A receipt that a clear removed is unknown whatever fails after it.
func TestAClearThatFailsAfterTheUnlinkIsUnknown(t *testing.T) {
	ctx := context.Background()
	lost := errors.New("lost")
	for name, spoil := range map[string]func(*File){
		"not durable": func(f *File) { f.sync = func(*os.File) error { return lost } },
		"not closed": func(f *File) {
			f.close = func(file *os.File) error { return errors.Join(file.Close(), lost) }
		},
	} {
		file, path := folder(t, "x", 0o600)
		spoil(file)
		if err := file.Clear(ctx); !errors.Is(err, lost) || failure.Of(err) != failure.Unknown {
			t.Error(name, err)
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Error(name, "left", err)
		}
	}
}

// The sums are what Node answers for the same JSON.stringify inputs.
func TestTheDigestsAreWhatTheTypeScriptDigested(t *testing.T) {
	file, _ := folder(t, text(), 0o600)
	removal, err := file.Remove(context.Background(), parent, effect)
	if err != nil || removal.Prior != priorSum {
		t.Fatal(removal, err)
	}
	removal = journal.Removal{ParentOperationID: "p", EffectID: "e", RootDevice: "1", RootInode: "2"}
	if got := removal.Digest(); got != withoutPrior {
		t.Fatal(got)
	}
	removal.Prior = priorSum
	if got := removal.Digest(); got != withPrior {
		t.Fatal(got)
	}
}

const (
	priorSum     = "001432d5a4a2305daab8f09c1284470477828d2de6c927978b519dbff3d23dfe"
	withPrior    = "24b86d03984438b2a3fe75512b3341a87aaee9c99926a06b12b0ad4c88d8ebc4"
	withoutPrior = "30cb61b5f63d85926361d427fbef1708d0fa4575366277de2a34ca90ef8ccf37"
)
