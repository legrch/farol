//go:build darwin || linux

package conversation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/pkg/descriptor"
)

// Whatever is at the record's name moves as it is to a name of its own, never
// over an earlier one, and the next reading finds no record.
func TestSetAsideMovesTheEntryAndReplacesNothing(t *testing.T) {
	ctx := context.Background()
	r := opened(t)
	if got := r.SetAsideConversation(ctx); got != repoport.SavedConversationWritten {
		t.Fatal("nothing there", got)
	}
	at := filepath.Join(records(r), name)
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	for index, place := range []func() error{
		func() error { return os.WriteFile(at, []byte("{cut"), 0o600) },
		func() error { return os.WriteFile(at, []byte("{cut again"), 0o000) },
		func() error { return os.Symlink(outside, at) },
		func() error { return os.Mkdir(at, 0o700) },
	} {
		number := index + 1
		if err := place(); err != nil {
			t.Fatal(err)
		}
		before, err := os.Lstat(at)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.SetAsideConversation(ctx); got != repoport.SavedConversationWritten {
			t.Fatal(number, got)
		}
		after, err := os.Lstat(filepath.Join(records(r), untoldName(number)))
		if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
			t.Fatal(number, "not the entry that stood", after, err)
		}
		if record, err := r.FindSavedConversation(ctx); record != nil || err != nil {
			t.Fatal(number, record, err)
		}
	}
	for aside, want := range map[string]string{
		untoldName(1): "{cut",
		untoldName(3): "outside",
	} {
		if raw, err := os.ReadFile(filepath.Join(records(r), aside)); err != nil || string(raw) != want {
			t.Error(aside, string(raw), err)
		}
	}
}

// What was set aside is untold until the owner was told, and its number stays
// taken after that.
func TestSetAsideStaysUntoldUntilTold(t *testing.T) {
	ctx := context.Background()
	r := opened(t)
	said := func(want bool) {
		t.Helper()
		if got, err := r.HasUntoldConversation(ctx); got != want || err != nil {
			t.Fatal("untold", got, err)
		}
	}
	set := func(content string) {
		t.Helper()
		if _, err := r.FindSavedConversation(ctx); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(records(r), name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := r.SetAsideConversation(ctx); got != repoport.SavedConversationWritten {
			t.Fatal(got)
		}
	}
	said(false)
	set("first")
	said(true)
	if got := r.MarkConversationTold(ctx); got != repoport.SavedConversationWritten {
		t.Fatal(got)
	}
	said(false)
	set("second")
	said(true)
	if got := r.MarkConversationTold(ctx); got != repoport.SavedConversationWritten {
		t.Fatal(got)
	}
	for aside, want := range map[string]string{
		asideName(1): "first",
		asideName(2): "second",
	} {
		if raw, err := os.ReadFile(filepath.Join(records(r), aside)); err != nil || string(raw) != want {
			t.Error(aside, string(raw), err)
		}
	}
	// Nothing to tell of is told of.
	if got := r.MarkConversationTold(ctx); got != repoport.SavedConversationWritten {
		t.Error(got)
	}
}

// A file is set aside under a free name and never over one that is taken.
func TestMoveNeverTakesATakenName(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"one", "two"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	directory, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	at := int(directory.Fd())
	if err := descriptor.RenameNew(at, "one", "two"); !errors.Is(err, unix.EEXIST) {
		t.Fatal("over a taken name", err)
	}
	if err := descriptor.RenameNew(at, "one", "three"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"two":   "two",
		"three": "one",
	} {
		if raw, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(raw) != want {
			t.Error(name, string(raw), err)
		}
	}
}

// A file this user may not open is one that no run could use.
func TestLoadNamesAFileThatCannotBeOpenedUnsafe(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens any file")
	}
	r := opened(t)
	if _, err := r.FindSavedConversation(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(records(r), name), []byte("{}"), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := r.FindSavedConversation(context.Background()); !errors.Is(err, repoport.ErrSavedConversationUnsafe) {
		t.Fatal(err)
	}
}

// A rename that fails is refused while the record still stands, and unproven
// once it does not.
func TestSetAsideSaysWhatAFailedRenameProves(t *testing.T) {
	ctx := context.Background()
	for label, row := range map[string]struct {
		moved bool
		want  repoport.SavedConversationWrite
	}{
		"nothing moved": {false, repoport.SavedConversationRefused},
		"moved":         {true, repoport.SavedConversationUnproven},
	} {
		r := opened(t)
		if _, err := r.FindSavedConversation(ctx); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(records(r), name), []byte("{cut"), 0o600); err != nil {
			t.Fatal(err)
		}
		r.system.moveAside = func(directory int, from, to string) error {
			if row.moved {
				if err := descriptor.RenameNew(directory, from, to); err != nil {
					return err
				}
			}
			return unix.EIO
		}
		if got := r.SetAsideConversation(ctx); got != row.want {
			t.Error(label, got)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got := opened(t).SetAsideConversation(cancelled); got != repoport.SavedConversationRefused {
		t.Error("cancelled", got)
	}
}

func TestToldSaysWhatAFailedFirstRenameProves(t *testing.T) {
	ctx := context.Background()
	r := opened(t)
	if _, err := r.FindSavedConversation(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(records(r), untoldName(1)), []byte("{cut"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.system.moveAside = func(int, string, string) error { return unix.EIO }
	if got := r.MarkConversationTold(ctx); got != repoport.SavedConversationRefused {
		t.Fatal("nothing moved", got)
	}
	r.system.moveAside = func(directory int, from, to string) error {
		if err := descriptor.RenameNew(directory, from, to); err != nil {
			t.Fatal(err)
		}
		return unix.EIO
	}
	if got := r.MarkConversationTold(ctx); got != repoport.SavedConversationUnproven {
		t.Fatal("moved", got)
	}
}
