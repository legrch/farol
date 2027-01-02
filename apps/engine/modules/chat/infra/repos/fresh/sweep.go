//go:build darwin || linux

package fresh

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/pkg/descriptor"
)

// Every fresh start leaves a session directory, whether or not anything was said
// in it, and nothing ever opens a former one: its path is known only to the
// process that made it, and the names are read only here and in Share, which
// refuses the root whether or not they are there. A session that holds nothing is
// removed by a later start, under its exclusive lock of the root, so that no
// session is live. "Nothing" is exactly what the three owners of a session write
// before the first message:
//
//	chat/chat-handoff.claim                  empty
//	chat/chat-lifecycle.claim                empty
//	chat/chat-lifecycle.json                 the first record of one backend, with no write,
//	                                         or that record as a Quit retired it, with no turn
//	chat/chat-results/chat-results.claim     what binds an empty result store, or empty
//
// or a part of it, where each file is there whole, empty or not at all. An
// interrupted start or removal can leave that. It can also leave a file torn in
// its first write, or the .tmp file of a replacement: these keep the session.
// So does a store that names other directories than those it is in, as one put
// back from a backup does, and anything else: a byte, a name, a mode, a held lock
// or a failed call.

// sweepTime bounds what a start spends on former sessions. A later start goes on
// with those that are left.
const sweepTime = time.Second

// untouchedBytes bounds a file of such a session; a longer one holds more.
const untouchedBytes = 4096

const (
	chatChild    = "chat"
	handoffName  = "chat-handoff.claim"
	journalClaim = "chat-lifecycle.claim"
	journalName  = "chat-lifecycle.json"
	resultsChild = "chat-results"
	resultsName  = "chat-results.claim"
)

// sweep removes the former sessions under the locked root that hold nothing. It
// reports no failure: what it cannot prove or remove stays. A lock that another
// holds is never waited for, also where this start waits for its predecessor.
// The session of the caller's own name stays, so that the name stays taken.
// It stops between two sessions when its time is over, never inside one.
func sweep(ctx context.Context, root int, own, profileID string, uid uint32) {
	limited, end := context.WithTimeout(ctx, sweepTime)
	defer end()
	// A name removed under the listing only lets it skip one to a later start.
	_ = list(limited, root, func(name string) error {
		if err := limited.Err(); err != nil {
			return err
		}
		generation, session := strings.CutPrefix(name, "fresh-")
		if raw, err := hex.DecodeString(generation); name != own && session && err == nil && len(raw) == sha256.Size && strings.ToLower(generation) == generation {
			discard(ctx, root, name, generation, profileID, uid)
		}
		return nil
	})
}

// untouched is one directory of a session that was proven to hold nothing: the
// open directory and the names to remove from it.
type untouched struct {
	held  []*os.File // the directory, and the files whose lock is held
	uid   uint32
	names []string
}

func (u *untouched) close() {
	for _, f := range u.held {
		_ = f.Close()
	}
}

// lock takes the file's lock or nothing: a context without the start's values
// gives no time to wait.
func lock(fd int) bool {
	return descriptor.Flock(context.Background(), fd, unix.LOCK_EX) == nil
}

// discard removes one session where it holds nothing.
func discard(ctx context.Context, root int, name, generation, profileID string, uid uint32) {
	u := &untouched{uid: uid}
	defer u.close()
	session, _, ok := u.directory(root, name)
	if !ok {
		return
	}
	inside, ok := u.entries(ctx, session, chatChild)
	if !ok {
		return
	}
	var chat, results int
	var chatRoot, resultsRoot journal.Root
	var chatNames, resultNames []string
	if len(inside) != 0 {
		if chat, chatRoot, ok = u.directory(session, chatChild); !ok {
			return
		}
		// The owners of a session hold this directory shared while they live.
		if !lock(chat) {
			return
		}
		if chatNames, ok = u.entries(ctx, chat, handoffName, journalClaim, journalName, resultsChild); !ok {
			return
		}
	}
	for _, leaf := range chatNames {
		switch leaf {
		case handoffName, journalClaim:
			if raw, ok := u.file(chat, leaf); !ok || len(raw) != 0 {
				return
			}
		case journalName:
			if raw, ok := u.file(chat, leaf); !ok || len(raw) != 0 && !emptyJournal(raw, generation, profileID, chatRoot) {
				return
			}
		case resultsChild:
			if results, resultsRoot, ok = u.directory(chat, leaf); !ok {
				return
			}
			if resultNames, ok = u.entries(ctx, results, resultsName); !ok {
				return
			}
			for _, leaf := range resultNames {
				if raw, ok := u.file(results, leaf); !ok || len(raw) != 0 && !emptyResults(raw, profileID, chatRoot, resultsRoot) {
					return
				}
			}
		}
	}
	// Deepest first, and each journal before the claim that guards it: what a
	// failure leaves is still a part of nothing.
	remove := func(at int, leaf string, flags int) bool { return unix.Unlinkat(at, leaf, flags) == nil }
	for _, leaf := range resultNames {
		if !remove(results, leaf, 0) {
			return
		}
	}
	for _, leaf := range []string{resultsChild, journalName, handoffName, journalClaim} {
		flags := 0
		if leaf == resultsChild {
			flags = unix.AT_REMOVEDIR
		}
		if slices.Contains(chatNames, leaf) && !remove(chat, leaf, flags) {
			return
		}
	}
	if len(inside) != 0 && !remove(session, chatChild, unix.AT_REMOVEDIR) {
		return
	}
	_ = remove(root, name, unix.AT_REMOVEDIR)
}

// directory opens a private directory of this user and says which one it is.
func (u *untouched) directory(at int, leaf string) (int, journal.Root, bool) {
	fd, err := unix.Openat(at, leaf, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, journal.Root{}, false
	}
	u.held = append(u.held, os.NewFile(uintptr(fd), leaf))
	var found unix.Stat_t
	ok := unix.Fstat(fd, &found) == nil && uint32(found.Mode) == unix.S_IFDIR|0700 && found.Uid == u.uid
	return fd, journal.Root{
		Device:   uint64(found.Dev),
		Inode:    uint64(found.Ino),
		OwnerUID: found.Uid,
	}, ok
}

// entries lists a directory that holds no other names than these.
func (u *untouched) entries(ctx context.Context, directory int, allowed ...string) (names []string, ok bool) {
	err := list(ctx, directory, func(name string) error {
		for _, expected := range allowed {
			if name == expected {
				names = append(names, name)
				return nil
			}
		}
		return errUnexplainedEntry
	})
	return names, err == nil
}

// file reads a small private file that nothing locks, and keeps it locked.
func (u *untouched) file(at int, leaf string) ([]byte, bool) {
	fd, err := unix.Openat(at, leaf, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(fd), leaf)
	u.held = append(u.held, f)
	var found unix.Stat_t
	if unix.Fstat(fd, &found) != nil || uint32(found.Mode) != unix.S_IFREG|0600 || found.Uid != u.uid || found.Nlink != 1 || found.Size > untouchedBytes {
		return nil, false
	}
	if !lock(fd) {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, untouchedBytes+1))
	return raw, err == nil && int64(len(raw)) == int64(found.Size)
}

// emptyJournal says whether raw is exactly the record a lifecycle journal begins
// with, for the backend the session is named after and the directory it is in, or
// that record with the retirement a Quit writes over it when no turn was made: no
// write and no predecessor. The bytes are compared whole, so that a field this does
// not know, or one said twice, keeps the session.
func emptyJournal(raw []byte, generation, profileID string, root journal.Root) bool {
	var held struct {
		Root         journal.Root             `json:"root"`
		Incarnations []string                 `json:"incarnations"`
		Retirement   *journal.RetirementWrite `json:"retirement"`
		Version      int                      `json:"version"`
		Scope        journal.Scope            `json:"scope"`
		Writes       []struct{}               `json:"writes"`
	}
	if json.Unmarshal(raw, &held) != nil {
		return false
	}
	if held.Version != 3 || held.Root != root || held.Scope.ProfileID != profileID || digest.Of([]byte(held.Scope.BackendGeneration)) != generation {
		return false
	}
	held.Incarnations, held.Writes = []string{held.Scope.BackendGeneration}, []struct{}{}
	if held.Retirement != nil {
		held.Retirement = &journal.RetirementWrite{
			Scope:    held.Scope,
			Root:     held.Root,
			Revision: 1,
			Turns:    []journal.RetirementTurn{},
		}
	}
	canonical, err := json.Marshal(held)
	return err == nil && bytes.Equal(raw, canonical)
}

// emptyResults says whether raw is exactly the binding a result store of this
// profile begins with. It names the two directories the store is in and holds no
// result.
func emptyResults(raw []byte, profileID string, root, storage journal.Root) bool {
	var binding struct {
		Version     uint32
		ProfileID   string
		Root        journal.Root
		StorageRoot journal.Root
	}
	if json.Unmarshal(raw, &binding) != nil || binding.Version != 1 || binding.ProfileID != profileID || binding.Root != root || binding.StorageRoot != storage {
		return false
	}
	canonical, err := json.Marshal(binding)
	return err == nil && bytes.Equal(raw, canonical)
}
