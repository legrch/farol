//go:build darwin || linux

package fresh_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	freshrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/fresh"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	resultrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/profile"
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
	return profile.Root{
		Path:      path,
		ProfileID: "profile-1",
		Device:    uint64(st.Dev),
		Inode:     uint64(st.Ino),
		OwnerUID:  st.Uid,
		Mode:      uint32(st.Mode),
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// stores are the owners of one session while it is live.
type stores struct {
	scope   journal.Scope
	roots   handoffrepo.Roots
	journal *lifecyclerepo.Repo
	handoff *handoffrepo.Repo
}

// idle is a session of a start in which nothing was said, as its owners make it.
// It answers with the session's directory.
func idle(t *testing.T, root profile.Root, generation string) string {
	t.Helper()
	return made(t, root, generation, func(*testing.T, stores) {})
}

// made is such a session in which its owners did something more.
func made(t *testing.T, root profile.Root, generation string, more func(*testing.T, stores)) string {
	t.Helper()
	ctx := context.Background()
	session, err := freshrepo.Acquire(ctx, root, generation)
	must(t, err)
	chat := session.Root()
	directory := filepath.Dir(chat.Path)
	var st unix.Stat_t
	must(t, unix.Lstat(directory, &st))
	live := stores{
		scope: journal.Scope{
			ProfileID:         root.ProfileID,
			BackendGeneration: generation,
		},
		roots: handoffrepo.RootsOf(profile.Binding{
			Root:      directory,
			ProfileID: root.ProfileID,
			Device:    uint64(st.Dev),
			Inode:     uint64(st.Ino),
		}, chat),
	}
	results, err := resultrepo.NewNative(ctx, ctx, resultrepo.Root{
		Path:      chat.Path,
		ProfileID: chat.ProfileID,
		Identity:  live.roots.Chat.Identity,
	}, live.scope, resultrepo.TextLimits(), "create")
	must(t, err)
	live.handoff, err = handoffrepo.New(ctx, live.roots)
	must(t, err)
	live.journal, err = lifecyclerepo.New(ctx, lifecyclerepo.Root{
		Path:      chat.Path,
		ProfileID: chat.ProfileID,
		Device:    chat.Device,
		Inode:     chat.Inode,
		OwnerUID:  chat.OwnerUID,
	},
		lifecyclerepo.Limits{
			Bytes:   1 << 20,
			Records: 1000,
		})
	must(t, err)
	_, err = live.journal.OpenJournal(ctx, live.scope)
	must(t, err)
	more(t, live)
	must(t, live.journal.Close())
	must(t, live.handoff.Close())
	must(t, results.Close())
	must(t, session.Close())
	return directory
}

// retire is what a Quit writes where no turn was made.
func retire(t *testing.T, s stores) *journal.RetirementReceipt {
	t.Helper()
	receipt, err := s.journal.RetireJournal(context.Background(), journal.RetirementWrite{
		Scope:    s.scope,
		Root:     s.roots.Chat.Identity,
		Revision: 1,
		Turns:    []journal.RetirementTurn{},
	})
	must(t, err)
	return receipt
}

// later starts another session, whose start sweeps the root.
func later(t *testing.T, root profile.Root) {
	t.Helper()
	session, err := freshrepo.Acquire(context.Background(), root, "a-later-start")
	must(t, err)
	must(t, session.Close())
}

// tree is every name under a directory, with the bytes of each file.
func tree(t *testing.T, directory string) (names []string) {
	t.Helper()
	must(t, filepath.WalkDir(directory, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(directory, path)
		if err != nil {
			return err
		}
		var raw []byte
		if entry.Type().IsRegular() {
			raw, err = os.ReadFile(path)
		}
		names = append(names, name+" "+entry.Type().String()+" "+string(raw))
		return err
	}))
	return names
}

// The next start removes a session in which nothing was said, with the stores
// the product itself made, and a part of one that holds only empty files.
func TestAStartRemovesFormerSessionsThatHoldNothing(t *testing.T) {
	root := chatRoot(t)
	whole := idle(t, root, "whole")
	if _, err := os.Stat(filepath.Join(whole, "chat", "chat-lifecycle.json")); err != nil {
		t.Fatal("the stores made no journal", tree(t, whole))
	}
	quit := made(t, root, "quit", func(t *testing.T, s stores) { retire(t, s) })
	removed := []string{quit}
	// The second start already removed what the first left.
	if _, err := os.Lstat(whole); !os.IsNotExist(err) {
		t.Fatal("kept", whole, tree(t, whole))
	}
	for n, parts := range [][]string{
		nil,
		{"chat/"},
		{"chat/", "chat/chat-handoff.claim", "chat/chat-lifecycle.claim"},
		{"chat/", "chat/chat-handoff.claim", "chat/chat-lifecycle.claim", "chat/chat-lifecycle.json"},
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
	if freshrepo.Share(context.Background(), int(at.Fd())) == nil {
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
	torn := func(relative string) func(*testing.T, string) {
		return func(t *testing.T, session string) {
			path := filepath.Join(session, relative)
			info, err := os.Stat(path)
			must(t, err)
			must(t, os.Truncate(path, info.Size()/2))
		}
	}
	// restored puts the same files into another directory of the same name, and
	// drops those that the case is not about.
	restored := func(relative string, dropped ...string) func(*testing.T, string) {
		return func(t *testing.T, session string) {
			path, before := filepath.Join(session, relative), filepath.Join(filepath.Dir(session), "..", "before")
			must(t, os.Rename(path, before))
			must(t, os.Mkdir(path, 0700))
			entries, err := os.ReadDir(before)
			must(t, err)
			for _, entry := range entries {
				must(t, os.Rename(filepath.Join(before, entry.Name()), filepath.Join(path, entry.Name())))
			}
			for _, name := range dropped {
				must(t, os.RemoveAll(filepath.Join(session, name)))
			}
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
		"a journal torn in a write":    torn(journalFile),
		"a results claim torn":         torn(results),
		"a replacement left behind":    put("chat/.chat-lifecycle-0123456789abcdef.tmp"),
		"a restored session":           restored("chat"),
		"a restored journal":           restored("chat", "chat/chat-results"),
		"results of another chat root": restored("chat", journalFile),
		"results of another directory": restored("chat/chat-results"),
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

// say commits one turn through the journal's owner: its admission, and where
// sent, all of it up to a message of which nobody knows whether it was sent.
func say(t *testing.T, s stores, sent bool) {
	t.Helper()
	const digest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	b := turn.TurnBinding{
		ProfileID:         s.scope.ProfileID,
		BackendGeneration: s.scope.BackendGeneration,
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "task",
		TaskEpoch:         1,
		ParticipantID:     "participant",
		TurnID:            "turn",
		OperationID:       "operation",
		TurnGeneration:    1,
	}
	id := turn.Identity{
		ProfileID:   b.ProfileID,
		OwnerID:     b.OwnerID,
		SessionID:   b.SessionID,
		TaskID:      b.TaskID,
		TurnID:      b.TurnID,
		OperationID: b.OperationID,
		Generation:  b.TurnGeneration,
	}
	q, err := turn.NewQueue(b.ProfileID, b.BackendGeneration)
	must(t, err)
	var now turn.Snapshot
	var revision uint64
	commit := func(kind, effect, intent string, after turn.Snapshot, err error) {
		t.Helper()
		must(t, err)
		_, err = s.journal.CommitJournal(context.Background(), repoport.JournalWrite{
			Scope:            s.scope,
			PreviousRevision: revision,
			Revision:         revision + 1,
			Entry: repoport.JournalEntry{
				Binding:      b,
				Kind:         journal.Kind(kind),
				Before:       now,
				After:        after,
				Effect:       effect,
				IntentDigest: intent,
				Closed:       after.HasResult,
			},
		})
		must(t, err)
		now, revision = after, revision+1
	}
	after, err := q.Admit(id, digest)
	commit("admit", "", digest, after, err)
	if !sent {
		return
	}
	after, err = q.Enqueue(id)
	commit("enqueue", "", "", after, err)
	reservation, err := q.Reserve()
	must(t, err)
	after, err = q.Snapshot(id)
	commit("reserve", "prepare", "", after, err)
	after, err = q.Bind(reservation, turn.Document{
		ProviderState:      turn.ProviderHome,
		ViewID:             "view",
		ViewGeneration:     1,
		DocumentGeneration: 1,
	})
	commit("prepared", "", "", after, err)
	after, err = q.Dispatch(now.Binding)
	commit("dispatch", "send", "", after, err)
	after, err = q.Finish(now.Binding, turn.Result{
		ID:      "result",
		Outcome: turn.UnknownOutcome,
		Code:    "SEND_OUTCOME_UNKNOWN",
	})
	commit("send-settled", "", "", after, err)
}

// What the owners of a session wrote in it outlives every later start.
func TestStartsKeepWhatTheOwnersOfASessionWrote(t *testing.T) {
	for label, more := range map[string]func(*testing.T, stores){
		"a turn":             func(t *testing.T, s stores) { say(t, s, false) },
		"an unknown outcome": func(t *testing.T, s stores) { say(t, s, true) },
		"a handoff step": func(t *testing.T, s stores) {
			receipt := retire(t, s)
			binding := handoff.Binding{
				ProfileID:         s.scope.ProfileID,
				BackendGeneration: s.scope.BackendGeneration,
				BuildID:           "build",
				HostLifetimeID:    "host",
				ChildLaunchID:     "child",
				ParentRoot:        s.roots.Parent.Identity,
				ChatRoot:          s.roots.Chat.Identity,
			}
			_, err := s.handoff.PublishHandoff(context.Background(), repoport.HandoffParams{
				PriorDigest: [32]byte{},
				Record: handoff.Record{
					Version: 1,
					Stage:   handoff.Captured,
					Origin:  handoff.LiveOwner,
					Publication: handoff.Publication{
						Binding:       binding,
						HandoffID:     "handoff",
						ReceiptDigest: receipt.PublicationDigest,
					},
					Receipt: *receipt,
				},
			})
			must(t, err)
		},
	} {
		t.Run(label, func(t *testing.T) {
			root := chatRoot(t)
			session := made(t, root, "first", more)
			before := tree(t, session)
			for _, generation := range []string{"second", "third"} {
				idle(t, root, generation)
				if after := tree(t, session); !slices.Equal(before, after) {
					t.Fatal(generation, before, after)
				}
			}
		})
	}
}

// A start that waits for its predecessor waits for no former session. The clock
// of the test moves only while something waits.
func TestAStartNeverWaitsForAFormerSession(t *testing.T) {
	for _, held := range []string{"chat", "chat/chat-lifecycle.claim"} {
		t.Run(filepath.Base(held), func(t *testing.T) {
			root := chatRoot(t)
			session := idle(t, root, "held")
			holder, err := os.Open(filepath.Join(session, held))
			must(t, err)
			defer holder.Close()
			must(t, unix.Flock(int(holder.Fd()), unix.LOCK_EX|unix.LOCK_NB))
			before := tree(t, session)
			synctest.Test(t, func(t *testing.T) {
				began := time.Now()
				next, err := freshrepo.Acquire(descriptor.AwaitPredecessor(context.Background(), began.Add(time.Minute)), root, "next")
				must(t, err)
				must(t, next.Close())
				if waited := time.Since(began); waited != 0 {
					t.Fatal("waited", waited)
				}
			})
			if after := tree(t, session); !slices.Equal(before, after) {
				t.Fatal(before, after)
			}
		})
	}
}

// slow is a context of which every look takes a hundredth of a second, on the
// clock of the test. It ends at until, where that is set.
type slow struct {
	context.Context
	until time.Time
}

func (s slow) Err() error {
	time.Sleep(10 * time.Millisecond)
	if !s.until.IsZero() && time.Now().After(s.until) {
		return context.DeadlineExceeded
	}
	return nil
}

// backlog is n former sessions that hold nothing, and what each looks like.
func backlog(t *testing.T, root profile.Root, n int) (whole []string) {
	t.Helper()
	for i := range n {
		chat := filepath.Join(root.Path, fmt.Sprintf("fresh-%064d", i), "chat")
		must(t, os.MkdirAll(chat, 0700))
		for _, claim := range []string{"chat-handoff.claim", "chat-lifecycle.claim"} {
			must(t, os.WriteFile(filepath.Join(chat, claim), nil, 0600))
		}
		whole = tree(t, filepath.Dir(chat))
	}
	return whole
}

// leftOf are the sessions of a backlog that are still there, each of them whole.
func leftOf(t *testing.T, root profile.Root, whole []string) int {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(root.Path, "fresh-"+strings.Repeat("0", 60)+"*"))
	must(t, err)
	for _, session := range left {
		if now := tree(t, session); !slices.Equal(now, whole) {
			t.Fatal("removed in part:", session, now)
		}
	}
	return len(left)
}

// A backlog takes a start no longer than the sweep's own time: the start goes on,
// and a later one goes on with the rest.
func TestAStartLeavesALongBacklogToLaterStarts(t *testing.T) {
	const sessions = 100
	root := chatRoot(t)
	whole := backlog(t, root, sessions)
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		session, err := freshrepo.Acquire(slow{Context: context.Background()}, root, "first")
		must(t, err)
		must(t, session.Close())
		if took := time.Since(began); took < time.Second || took > 2*time.Second {
			t.Fatal("took", took)
		}
	})
	left := leftOf(t, root, whole)
	if left == 0 || left == sessions {
		t.Fatal("left", left)
	}
	// Give the remaining file work a stationary clock. Only slow.Err advances
	// the first sweep, and this start has no simulated delays.
	synctest.Test(t, func(t *testing.T) { later(t, root) })
	if left = leftOf(t, root, whole); left != 0 {
		t.Fatal("left by a later start", left)
	}
}

// A start whose own time ends while it removes sessions is refused and makes none.
func TestAStartThatEndsWhileItRemovesSessionsIsRefused(t *testing.T) {
	const sessions = 100
	root := chatRoot(t)
	whole := backlog(t, root, sessions)
	synctest.Test(t, func(t *testing.T) {
		session, err := freshrepo.Acquire(slow{context.Background(), time.Now().Add(500 * time.Millisecond)}, root, "first")
		if err == nil {
			_ = session.Close()
			t.Fatal("a start that ended was admitted")
		}
	})
	if left := leftOf(t, root, whole); left == 0 || left == sessions {
		t.Fatal("left", left)
	}
	if _, err := os.Lstat(filepath.Join(root.Path, name("first"))); !os.IsNotExist(err) {
		t.Fatal("made its session", err)
	}
}
