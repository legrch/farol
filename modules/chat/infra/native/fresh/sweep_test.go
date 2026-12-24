//go:build darwin || linux

package fresh_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/infra/native/fresh"
	"github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/modules/chat/infra/result"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// chatRoot is a Chat root no owner used yet.
func chatRoot(t *testing.T) profile.Root {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	path = filepath.Join(path, "chat")
	must(t, os.Mkdir(path, 0700))
	var st unix.Stat_t
	must(t, unix.Lstat(path, &st))
	return profile.Root{Path: path, ProfileID: "profile-1", Device: uint64(st.Dev), Inode: uint64(st.Ino), OwnerUID: st.Uid, Mode: uint32(st.Mode)}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// idle is a session of a start in which nothing was said: the claim, and the
// stores as their owners make them. It answers with the session's directory.
func idle(t *testing.T, root profile.Root, generation string) string {
	t.Helper()
	return made(t, root, generation, false)
}

// made is such a session, ended by a Quit where asked.
func made(t *testing.T, root profile.Root, generation string, quit bool) string {
	t.Helper()
	ctx := context.Background()
	session, err := fresh.Acquire(ctx, root, generation)
	must(t, err)
	chat := session.Root()
	scope := journal.Scope{ProfileID: root.ProfileID, BackendGeneration: generation}
	identity := journal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
	results, err := result.NewNative(ctx, ctx, result.Root{Path: chat.Path, ProfileID: chat.ProfileID, Identity: identity}, scope, result.TextLimits(), "create")
	must(t, err)
	journaled, err := lifecycle.New(ctx, lifecycle.Root{Path: chat.Path, ProfileID: chat.ProfileID, Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID},
		lifecycle.Limits{Bytes: 1 << 20, Records: 1000})
	must(t, err)
	_, err = journaled.OpenFresh(ctx, scope)
	must(t, err)
	if quit {
		// What the retirement of a backend without a turn writes.
		_, err = journaled.Retire(ctx, journal.RetirementWrite{Scope: scope, Root: identity, Revision: 1, Turns: []journal.RetirementTurn{}})
		must(t, err)
	}
	// The handoff owner's claim is an empty file of its own.
	must(t, os.WriteFile(filepath.Join(chat.Path, "chat-handoff.claim"), nil, 0600))
	must(t, journaled.Close())
	must(t, results.Close())
	must(t, session.Close())
	return filepath.Dir(chat.Path)
}

// later starts another session, whose start sweeps the root.
func later(t *testing.T, root profile.Root) {
	t.Helper()
	session, err := fresh.Acquire(context.Background(), root, "a-later-start")
	must(t, err)
	must(t, session.Close())
}

func tree(t *testing.T, directory string) (names []string) {
	t.Helper()
	must(t, filepath.WalkDir(directory, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(directory, path)
		names = append(names, name+" "+entry.Type().String())
		return err
	}))
	return names
}

// The next start removes a session in which nothing was said, with the stores
// the product itself made, and whatever part of it an interrupted start left.
func TestAStartRemovesFormerSessionsThatHoldNothing(t *testing.T) {
	root := chatRoot(t)
	whole := idle(t, root, "whole")
	if _, err := os.Stat(filepath.Join(whole, "chat", "chat-lifecycle.json")); err != nil {
		t.Fatal("the stores made no journal", tree(t, whole))
	}
	quit := made(t, root, "quit", true)
	removed := []string{quit}
	// The second start already removed what the first left.
	if _, err := os.Lstat(whole); !os.IsNotExist(err) {
		t.Fatal("kept", whole, tree(t, whole))
	}
	for n, parts := range [][]string{
		nil,
		{"chat/"},
		{"chat/", "chat/chat-handoff.claim", "chat/chat-lifecycle.claim"},
		{"chat/", "chat/chat-results/"},
		{"chat/", "chat/chat-results/", "chat/chat-results/chat-results.claim"},
	} {
		directory := filepath.Join(root.Path, "fresh-"+strings.Repeat("0", 63)+string(rune('a'+n)))
		must(t, os.Mkdir(directory, 0700))
		for _, part := range parts {
			if name, is := strings.CutSuffix(part, "/"); is {
				must(t, os.Mkdir(filepath.Join(directory, name), 0700))
			} else {
				must(t, os.WriteFile(filepath.Join(directory, part), nil, 0600))
			}
		}
		removed = append(removed, directory)
	}
	later(t, root)
	for _, directory := range removed {
		if _, err := os.Lstat(directory); !os.IsNotExist(err) {
			t.Error("kept", directory, tree(t, directory))
		}
	}
	// The session of the later start and the claim of the root stay.
	left, err := os.ReadDir(root.Path)
	must(t, err)
	if len(left) != 2 || left[0].Name() != name("a-later-start") || left[1].Name() != "fresh-session.claim" {
		t.Fatal(left)
	}
	// A root that only fresh sessions used still refuses an ordinary owner.
	at, err := os.Open(root.Path)
	must(t, err)
	defer at.Close()
	if fresh.Share(context.Background(), int(at.Fd())) == nil {
		t.Fatal("an ordinary owner was admitted")
	}
}

func name(generation string) string {
	sum := sha256.Sum256([]byte(generation))
	return "fresh-" + hex.EncodeToString(sum[:])
}

// Any doubt keeps the session, and all of it.
func TestAStartKeepsAFormerSessionOnAnyDoubt(t *testing.T) {
	const journalFile, results = "chat/chat-lifecycle.json", "chat/chat-results/chat-results.claim"
	edit := func(t *testing.T, path, old, new string) {
		t.Helper()
		raw, err := os.ReadFile(path)
		must(t, err)
		if !strings.Contains(string(raw), old) {
			t.Fatalf("%s holds no %s: %s", path, old, raw)
		}
		must(t, os.WriteFile(path, []byte(strings.Replace(string(raw), old, new, 1)), 0600))
	}
	put := func(relative string) func(*testing.T, string) {
		return func(t *testing.T, session string) {
			must(t, os.WriteFile(filepath.Join(session, relative), []byte("x"), 0600))
		}
	}
	changed := func(relative, old, new string) func(*testing.T, string) {
		return func(t *testing.T, session string) { edit(t, filepath.Join(session, relative), old, new) }
	}
	locked := func(relative string, how int) func(*testing.T, string) {
		return func(t *testing.T, session string) {
			held, err := os.Open(filepath.Join(session, relative))
			must(t, err)
			t.Cleanup(func() { _ = held.Close() })
			must(t, unix.Flock(int(held.Fd()), how|unix.LOCK_NB))
		}
	}
	cases := map[string]func(*testing.T, string){
		"a file beside the chat root": put("note"),
		"a file in the chat root":     put("chat/chat-handoff-0000.prepared"),
		"a result":                    put("chat/chat-results/0.result"),
		"a claim with a byte":         put("chat/chat-lifecycle.claim"),
		"a journal with a write":      changed(journalFile, `"writes":[]`, `"writes":[{}]`),
		"a journal said twice":        changed(journalFile, `"writes":[]`, `"writes":[{}],"writes":[]`),
		"a journal with a retirement": changed(journalFile, `"retirement":null`, `"retirement":{}`),
		"a retirement with a turn": changed(journalFile, `"retirement":null`,
			`"retirement":{"Scope":{},"Root":{},"PreviousRevision":0,"Revision":1,"Turns":[{}]}`),
		"a journal with a predecessor": changed(journalFile, `"incarnations":[`, `"incarnations":["before",`),
		"a journal with a field more":  changed(journalFile, `{"root":`, `{"more":1,"root":`),
		"a journal of another start":   changed(journalFile, `"BackendGeneration":"doubted"`, `"BackendGeneration":"other"`),
		"a journal of another profile": changed(journalFile, `"ProfileID":"profile-1"`, `"ProfileID":"profile-2"`),
		"a journal of another version": changed(journalFile, `"version":3`, `"version":4`),
		"results of another profile":   changed(results, `"ProfileID":"profile-1"`, `"ProfileID":"profile-2"`),
		"results with a field more":    changed(results, `{"Version":1`, `{"More":1,"Version":1`),
		"a claim another may read": func(t *testing.T, session string) {
			must(t, os.Chmod(filepath.Join(session, "chat/chat-handoff.claim"), 0640))
		},
		"a claim with a second name": func(t *testing.T, session string) {
			must(t, os.Link(filepath.Join(session, "chat/chat-handoff.claim"), filepath.Join(filepath.Dir(session), "..", "linked")))
		},
		"a link for a claim": func(t *testing.T, session string) {
			claim := filepath.Join(session, "chat/chat-handoff.claim")
			must(t, os.Remove(claim))
			must(t, os.Symlink("chat-lifecycle.claim", claim))
		},
		"a held claim":               locked("chat/chat-lifecycle.claim", unix.LOCK_EX),
		"a held result claim":        locked(results, unix.LOCK_EX),
		"a chat root an owner is in": locked("chat", unix.LOCK_SH),
	}
	for label, doubt := range cases {
		t.Run(label, func(t *testing.T) {
			root := chatRoot(t)
			session := idle(t, root, "doubted")
			doubt(t, session)
			before := tree(t, session)
			later(t, root)
			if after := tree(t, session); !slices.Equal(before, after) {
				t.Fatal(before, after)
			}
		})
	}
}

// Only a name a session can have is looked at.
func TestAStartLeavesOtherNamesAlone(t *testing.T) {
	root := chatRoot(t)
	// The claim of the root admits only these names beside itself.
	other := filepath.Join(root.Path, "fresh-"+strings.Repeat("A", 64))
	must(t, os.Mkdir(other, 0700))
	link := filepath.Join(root.Path, "fresh-"+strings.Repeat("b", 64))
	must(t, os.Symlink(other, link))
	later(t, root)
	for _, path := range []string{other, link} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatal(err)
		}
	}
}
