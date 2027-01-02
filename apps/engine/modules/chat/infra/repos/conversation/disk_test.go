//go:build darwin || linux

package conversation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

var errUnsafe = repoport.ErrSavedConversationUnsafe

// The directory is made private, and one that is not a directory of this user is
// not used by any call.
func TestDirectory(t *testing.T) {
	ctx := context.Background()
	record := made(t, "https://chatgpt.com/c/12345678")
	t.Run("open to others is closed", func(t *testing.T) {
		r := opened(t)
		if err := os.MkdirAll(records(r), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(records(r), 0o750); err != nil {
			t.Fatal(err)
		}
		if _, err := r.FindSavedConversation(ctx); err != nil {
			t.Fatal(err)
		}
		if got := mode(t, records(r)); got != 0o700 {
			t.Fatal(got)
		}
	})
	for _, tc := range []struct {
		name string
		make func(t *testing.T, r *Repo)
	}{
		{"of another user", func(_ *testing.T, r *Repo) { r.user++ }},
		{"a file", func(t *testing.T, r *Repo) {
			if err := os.MkdirAll(r.state, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(records(r), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := opened(t)
			tc.make(t, r)
			if got, err := r.FindSavedConversation(ctx); got != nil || !errors.Is(err, errUnsafe) {
				t.Fatal(got, err)
			}
			if answer := r.SaveConversation(ctx, record); answer != "refused" {
				t.Fatal(answer)
			}
			if answer := r.DeleteConversation(ctx); answer != "refused" {
				t.Fatal(answer)
			}
		})
	}
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// outside is a directory of the same user, open to the group, holding a record.
func outside(t *testing.T, path string, record conversation.Record) {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, name), encode(record), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o750); err != nil {
		t.Fatal(err)
	}
}

func untouched(t *testing.T, path string, record conversation.Record) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(path, name))
	if err != nil || string(raw) != string(encode(record)) || mode(t, path) != 0o750 {
		t.Fatalf("%s %o %v", raw, mode(t, path), err)
	}
}

// A link in place of the record directory is not followed by any call.
func TestDirectoryIsNotALink(t *testing.T) {
	ctx := context.Background()
	theirs, ours := made(t, "https://chatgpt.com/c/theirs00"), made(t, "https://chatgpt.com/c/ours0000")
	r := opened(t)
	other := filepath.Join(t.TempDir(), "other")
	outside(t, other, theirs)
	if err := os.MkdirAll(r.state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, records(r)); err != nil {
		t.Fatal(err)
	}
	if got, err := r.FindSavedConversation(ctx); got != nil || !errors.Is(err, errUnsafe) {
		t.Fatal(got, err)
	}
	if save, forget := r.SaveConversation(ctx, ours), r.DeleteConversation(ctx); save != "refused" || forget != "refused" {
		t.Fatal(save, forget)
	}
	untouched(t, other, theirs)
}

// What takes the directory's place after it was checked is neither given
// another mode nor written to.
func TestDirectoryReplacedBeforeItsModeChanges(t *testing.T) {
	ctx := context.Background()
	theirs, ours := made(t, "https://chatgpt.com/c/theirs00"), made(t, "https://chatgpt.com/c/ours0000")
	for _, linked := range []bool{false, true} {
		r := opened(t)
		if err := os.MkdirAll(records(r), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(records(r), 0o750); err != nil {
			t.Fatal(err)
		}
		moved, other := records(r)+"-moved", records(r)
		if linked {
			other = filepath.Join(t.TempDir(), "other")
		}
		change := r.system.chmod
		r.system.chmod = func(fd int, permission uint32) error {
			if err := os.Rename(records(r), moved); err != nil {
				t.Fatal(err)
			}
			outside(t, other, theirs)
			if linked {
				if err := os.Symlink(other, records(r)); err != nil {
					t.Fatal(err)
				}
			}
			return change(fd, permission)
		}
		if answer := r.SaveConversation(ctx, ours); answer != "unproven" {
			t.Fatal(linked, answer)
		}
		untouched(t, other, theirs)
		if got := mode(t, moved); got != 0o700 {
			t.Fatal("the opened directory kept", got)
		}
	}
}

// The state directory and what is above it may be reached through a link.
func TestDirectoryBelowALinkedState(t *testing.T) {
	ctx := context.Background()
	link := filepath.Join(t.TempDir(), "state")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	r, err := New(link)
	if err != nil {
		t.Fatal(err)
	}
	record := made(t, "https://chatgpt.com/c/12345678")
	if answer := r.SaveConversation(ctx, record); answer != "written" {
		t.Fatal(answer)
	}
	if got, err := r.FindSavedConversation(ctx); err != nil || got == nil || *got != record {
		t.Fatal(got, err)
	}
	if answer := r.DeleteConversation(ctx); answer != "written" {
		t.Fatal(answer)
	}
}

// A new record folder is a name in the state directory: that directory is synced
// before the save answers, once.
func TestANewRecordFolderIsSyncedBeforeSaveAnswers(t *testing.T) {
	ctx := context.Background()
	r := opened(t)
	var synced []string
	real := r.system.sync
	r.system.sync = func(file *os.File) error {
		if info, err := file.Stat(); err == nil && info.IsDir() {
			synced = append(synced, file.Name())
		}
		return real(file)
	}
	record := made(t, "https://chatgpt.com/c/first000")
	if answer := r.SaveConversation(ctx, record); answer != "written" || !slices.Equal(synced, []string{r.state, folder}) {
		t.Fatal(answer, synced)
	}
	synced = nil
	if answer := r.SaveConversation(ctx, record); answer != "written" || !slices.Equal(synced, []string{folder}) {
		t.Fatal(answer, synced)
	}
}

// Every change that makes the folder says that nothing is proven when the state
// directory cannot be synced.
func TestAStateDirectoryThatCannotBeSynced(t *testing.T) {
	ctx := context.Background()
	record := made(t, "https://chatgpt.com/c/first000")
	for name, change := range map[string]func(*Repo) repoport.SavedConversationWrite{
		"save":      func(r *Repo) repoport.SavedConversationWrite { return r.SaveConversation(ctx, record) },
		"clear":     func(r *Repo) repoport.SavedConversationWrite { return r.DeleteConversation(ctx) },
		"set aside": func(r *Repo) repoport.SavedConversationWrite { return r.SetAsideConversation(ctx) },
		"told":      func(r *Repo) repoport.SavedConversationWrite { return r.MarkConversationTold(ctx) },
	} {
		r := opened(t)
		r.system.sync = func(*os.File) error { return errInjected }
		if answer := change(r); answer != repoport.SavedConversationUnproven {
			t.Error(name, answer)
		}
	}
	// A read answers for nothing that has to last.
	r := opened(t)
	r.system.sync = func(*os.File) error { return errInjected }
	if saved, err := r.FindSavedConversation(ctx); saved != nil || err != nil {
		t.Fatal(saved, err)
	}
}

// A record folder whose name could not be synced, or that an earlier process left
// before it did so, is synced by the next change. It is not taken for proven
// because it is there.
func TestARecordFolderThatIsThereIsStillProven(t *testing.T) {
	ctx := context.Background()
	r := opened(t)
	record := made(t, "https://chatgpt.com/c/first000")
	failing := func(asked *Repo, failed *int) func(*os.File) error {
		return func(file *os.File) error {
			if file.Name() == asked.state {
				*failed++
				return errInjected
			}
			return file.Sync()
		}
	}
	failed := 0
	r.system.sync = failing(r, &failed)
	for attempt := 1; attempt <= 2; attempt++ {
		if answer := r.SaveConversation(ctx, record); answer != repoport.SavedConversationUnproven || failed != attempt {
			t.Fatal(attempt, answer, failed)
		}
	}
	next, err := New(r.state)
	if err != nil {
		t.Fatal(err)
	}
	failed = 0
	next.system.sync = failing(next, &failed)
	if answer := next.SaveConversation(ctx, record); answer != repoport.SavedConversationUnproven || failed != 1 {
		t.Fatal("after a restart", answer, failed)
	}
	next.system.sync = native().sync
	if answer := next.SaveConversation(ctx, record); answer != "written" {
		t.Fatal(answer)
	}
}

// A folder removed under a running engine is made and proven again.
func TestARemovedRecordFolderIsProvenAgain(t *testing.T) {
	ctx := context.Background()
	r := opened(t)
	record := made(t, "https://chatgpt.com/c/first000")
	if answer := r.SaveConversation(ctx, record); answer != "written" {
		t.Fatal(answer)
	}
	if err := os.RemoveAll(filepath.Join(r.state, folder)); err != nil {
		t.Fatal(err)
	}
	r.system.sync = func(file *os.File) error {
		if file.Name() == r.state {
			return errInjected
		}
		return file.Sync()
	}
	if answer := r.SaveConversation(ctx, record); answer != repoport.SavedConversationUnproven {
		t.Fatal(answer)
	}
}
