//go:build darwin || linux

package recovery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	recoverydomain "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"golang.org/x/sys/unix"
)

// Preservation refuses before any effect without its context, rechecks and
// exact plan; its effects are pinned by the boot native preparation tests.
func TestPreserveRefusesBeforeAnyEffect(t *testing.T) {
	ok := func() error { return nil }
	rechecks := store.RecoveryRechecks{Handoff: ok, Lifecycle: ok, Results: ok}
	in := recoverydomain.EmptyRecoveryInput{Selection: recoverydomain.EmptyRecoverySelection{OperationID: "op"}}
	v := recoverydomain.EmptyRecoveryInspection{Plan: recoverydomain.EmptyRecoveryPlan{Selection: in.Selection}}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	changed := errors.New("changed")
	for name, c := range map[string]struct {
		ctx      context.Context
		v        recoverydomain.EmptyRecoveryInspection
		rechecks store.RecoveryRechecks
	}{
		"cancelled":         {cancelled, v, rechecks},
		"no rechecks":       {context.Background(), v, store.RecoveryRechecks{}},
		"other selection":   {context.Background(), recoverydomain.EmptyRecoveryInspection{}, rechecks},
		"handoff changed":   {context.Background(), v, store.RecoveryRechecks{Handoff: func() error { return changed }, Lifecycle: ok, Results: ok}},
		"lifecycle changed": {context.Background(), v, store.RecoveryRechecks{Handoff: ok, Lifecycle: func() error { return changed }, Results: ok}},
		"results changed":   {context.Background(), v, store.RecoveryRechecks{Handoff: ok, Lifecycle: ok, Results: func() error { return changed }}},
		"absent parent":     {context.Background(), v, rechecks},
	} {
		if p, err := preserve(c.ctx, in, c.v, c.rechecks); p != nil || err != handoff.Refused {
			t.Errorf("%s: preserve = %v, %v", name, p, err)
		}
	}
	if p, err := (Archive{}).Preserve(cancelled, in, v, rechecks); p != nil || err != handoff.Refused {
		t.Fatalf("Archive.Preserve = %v, %v", p, err)
	}
}

// preservationKinds are the two preservations. Each has one hook that runs
// after the permanent intent and before the archive rename, its last chance to
// meet a name that appeared since the plan was made.
var preservationKinds = []string{"empty", "nonempty"}

// preserveProfile runs one preservation of a disposable qualified profile into
// the named archive, calling last just before the archive rename.
func preserveProfile(t *testing.T, kind, archive string, last func(root string)) (string, *Preservation, error) {
	t.Helper()
	binding, computer, chat, task := qualifiedProfile(t)
	writePrivate(t, filepath.Join(chat.Path, "chat-lifecycle.json"), "{}")
	ok := func() error { return nil }
	if kind == "empty" {
		calls := 0
		results := func() error {
			if calls++; calls == 2 {
				last(binding.Root)
			}
			return nil
		}
		in := recoverydomain.EmptyRecoveryInput{Profile: recoverydomain.RecoveryProfile(binding), Selection: recoverydomain.EmptyRecoverySelection{OperationID: "op"}}
		v := recoverydomain.EmptyRecoveryInspection{Plan: recoverydomain.EmptyRecoveryPlan{Selection: in.Selection, ArchiveName: archive}, Computer: recoverydomain.RecoveryRoot(computer), Chat: recoverydomain.RecoveryRoot(chat), Task: recoverydomain.RecoveryRoot(task)}
		p, err := preserve(context.Background(), in, v, store.RecoveryRechecks{Handoff: ok, Lifecycle: ok, Results: results})
		return binding.Root, p, err
	}
	original := func() error {
		last(binding.Root)
		return nil
	}
	in := recoverydomain.PreservedRecoveryInput{Profile: recoverydomain.RecoveryProfile(binding), Selection: recoverydomain.PreservedRecoverySelection{OperationID: "op"}}
	v := recoverydomain.PreservedRecoveryInspection{Plan: recoverydomain.PreservedRecoveryPlan{Selection: in.Selection, ArchiveName: archive}, Computer: recoverydomain.RecoveryRoot(computer), Chat: recoverydomain.RecoveryRoot(chat), Task: recoverydomain.RecoveryRoot(task)}
	p, err := preserveNonempty(context.Background(), in, v, store.PreservedRechecks{Handoff: ok, Lifecycle: ok, Results: ok, Original: original, Started: func() {}})
	return binding.Root, p, err
}

// requireUnmoved requires the Chat still in place after a refused rename, with
// the permanent intent already written: the outcome stays unknown.
func requireUnmoved(t *testing.T, root string, p *Preservation, err error, cause error) {
	t.Helper()
	if p != nil || !errors.Is(err, handoff.Unknown) || !errors.Is(err, cause) {
		t.Fatalf("preserve = %v, %v, want unknown with %v", p, err, cause)
	}
	if got, err := os.ReadFile(filepath.Join(root, "chat", "chat-lifecycle.json")); err != nil || string(got) != "{}" {
		t.Fatal("the Chat moved", string(got), err)
	}
	if _, err := os.Lstat(PendingPath(root)); err != nil {
		t.Fatal("no intent", err)
	}
}

func TestPreserveArchivesTheChatAndStartsAFreshOne(t *testing.T) {
	for _, kind := range preservationKinds {
		t.Run(kind, func(t *testing.T) {
			var chat unix.Stat_t
			root, p, err := preserveProfile(t, kind, "chat-retired-op", func(root string) {
				if err := unix.Lstat(filepath.Join(root, "chat"), &chat); err != nil {
					t.Fatal(err)
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			archive := statRoot(t, filepath.Join(root, "chat-retired-op"))
			fresh := statRoot(t, filepath.Join(root, "chat"))
			if p.Archive.Path != archive.Path || p.Archive.Inode != uint64(chat.Ino) || archive.Inode != uint64(chat.Ino) || p.NewChat.Inode != fresh.Inode || fresh.Inode == archive.Inode {
				t.Fatalf("preservation = %+v", p)
			}
			if entries, err := os.ReadDir(fresh.Path); err != nil || len(entries) != 0 {
				t.Fatal("the fresh Chat is not empty", entries, err)
			}
		})
	}
}

// The archive rename never replaces a name, not even an empty directory, which
// a plain rename of a directory would.
func TestPreserveArchiveRenameNeverReplaces(t *testing.T) {
	for _, kind := range preservationKinds {
		t.Run(kind, func(t *testing.T) {
			var occupant unix.Stat_t
			root, p, err := preserveProfile(t, kind, "chat-retired-op", func(root string) {
				path := filepath.Join(root, "chat-retired-op")
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				if err := unix.Lstat(path, &occupant); err != nil {
					t.Fatal(err)
				}
			})
			requireUnmoved(t, root, p, err, unix.EEXIST)
			if got := statRoot(t, filepath.Join(root, "chat-retired-op")); got.Inode != uint64(occupant.Ino) {
				t.Fatal("the occupant was replaced")
			}
		})
	}
}

// The archive rename follows no link on the way to its name.
func TestPreserveArchiveRenameFollowsNoLink(t *testing.T) {
	for _, kind := range preservationKinds {
		t.Run(kind, func(t *testing.T) {
			root, p, err := preserveProfile(t, kind, "through/name", func(root string) {
				if err := os.Mkdir(filepath.Join(root, "deeper"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("deeper", filepath.Join(root, "through")); err != nil {
					t.Fatal(err)
				}
			})
			requireUnmoved(t, root, p, err, linkedArchiveCause)
		})
	}
}
