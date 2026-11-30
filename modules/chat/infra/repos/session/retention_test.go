//go:build darwin || linux

package session

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// layout mirrors the profile: <state>/go-core/chat holds fresh-* directories.
func layout(t *testing.T) (chat, sessions string) {
	t.Helper()
	state := t.TempDir()
	chat = filepath.Join(state, "go-core", "chat")
	if err := os.MkdirAll(chat, 0700); err != nil {
		t.Fatal(err)
	}
	return chat, filepath.Join(state, "retention", "sessions")
}

func seed(t *testing.T, chat string, count int, age time.Duration, label string) {
	t.Helper()
	when := time.Now().Add(-age)
	for n := 0; n < count; n++ {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s-%d", label, n)))
		dir := filepath.Join(chat, "fresh-"+hex.EncodeToString(sum[:]))
		if err := os.MkdirAll(filepath.Join(dir, "chat"), 0700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "chat", "journal")
		if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{file, filepath.Join(dir, "chat"), dir} {
			if err := os.Chtimes(p, when, when); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func count(t *testing.T, chat string) int {
	t.Helper()
	entries, err := os.ReadDir(chat)
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestRetainValues(t *testing.T) {
	for name, tc := range map[string]struct {
		count, left int
		age         time.Duration
	}{
		"under the trigger young stay":       {511, 511, 5 * 24 * time.Hour},
		"under the trigger old still go":     {100, 0, 40 * 24 * time.Hour},
		"inside the one-day floor":           {600, 600, 12 * time.Hour},
		"older than 30 days goes in batches": {512, 512 - 256, 31 * 24 * time.Hour},
		"over the trigger goes to 384":       {600, 384, 5 * 24 * time.Hour},
		"29 days is kept below the trigger":  {100, 100, 29 * 24 * time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			chat, sessions := layout(t)
			seed(t, chat, tc.count, tc.age, name)
			Retain(chat, time.Now())
			if got := count(t, chat); got != tc.left {
				t.Fatalf("left %d, want %d", got, tc.left)
			}
			firstRuns, _ := filepath.Glob(filepath.Join(sessions, "run-*"))
			Retain(chat, time.Now())
			for _, run := range firstRuns {
				if _, err := os.Lstat(run); !os.IsNotExist(err) {
					t.Fatal("leftover run directory kept", run)
				}
			}
		})
	}
}

func TestRetainBatchIsBoundedAndOldestLeaveFirst(t *testing.T) {
	chat, _ := layout(t)
	seed(t, chat, 300, 40*24*time.Hour, "ancient")
	seed(t, chat, 300, 2*24*time.Hour, "recent")
	Retain(chat, time.Now())
	if got := count(t, chat); got != 600-256 {
		t.Fatal("at most 256 leave in one pass", got)
	}
	for n := 0; n < 300; n++ {
		sum := sha256.Sum256([]byte(fmt.Sprintf("recent-%d", n)))
		if _, err := os.Lstat(filepath.Join(chat, "fresh-"+hex.EncodeToString(sum[:]))); err != nil {
			t.Fatal("a younger directory left before an older one", err)
		}
	}
}

func TestRetainKeepsFutureMtimeAndLiveJournalAge(t *testing.T) {
	chat, _ := layout(t)
	seed(t, chat, 520, 40*24*time.Hour, "old")
	future := time.Now().Add(time.Hour)
	dir := filepath.Join(chat, "fresh-"+hex.EncodeToString(make([]byte, 32)))
	if err := os.MkdirAll(filepath.Join(dir, "chat"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(dir, future, future); err != nil {
		t.Fatal(err)
	}
	// A recent write inside chat/ keeps an otherwise old directory.
	sum := sha256.Sum256([]byte("old-0"))
	live := filepath.Join(chat, "fresh-"+hex.EncodeToString(sum[:]), "chat", "journal")
	now := time.Now()
	if err := os.Chtimes(live, now, now); err != nil {
		t.Fatal(err)
	}
	Retain(chat, time.Now())
	for _, kept := range []string{dir, filepath.Dir(filepath.Dir(live))} {
		if _, err := os.Lstat(kept); err != nil {
			t.Fatal("a young or future-dated directory was removed", kept, err)
		}
	}
}

func genName(label string) string {
	sum := sha256.Sum256([]byte(label))
	return "fresh-" + hex.EncodeToString(sum[:])
}

// stage builds a leftover run directory holding staged generations, each with
// its tombstone, as a crashed pass would leave them.
func stage(t *testing.T, sessions, run string, labels ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(sessions, "pruned"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, label := range labels {
		name := genName(label)
		if err := os.MkdirAll(filepath.Join(sessions, run, name, "chat"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sessions, "pruned", name[6:]), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRetainFailsOpenAndRecoversStrayRuns(t *testing.T) {
	chat, sessions := layout(t)
	seed(t, chat, 600, 5*24*time.Hour, "fail")
	stage(t, sessions, "run-crashed", "crashed-a", "crashed-b")
	if err := os.Chmod(sessions, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sessions, 0700) })
	Retain(chat, time.Now())
	if got := count(t, chat); got != 600 {
		t.Fatal("a failed cleanup must stop pruning", got)
	}
	if err := os.Chmod(sessions, 0700); err != nil {
		t.Fatal(err)
	}
	Retain(chat, time.Now())
	if _, err := os.Lstat(filepath.Join(sessions, "run-crashed")); !os.IsNotExist(err) {
		t.Fatal("stray run directory kept", err)
	}
	if got := count(t, chat); got != 384 {
		t.Fatal("pruning did not resume after cleanup", got)
	}
}

func TestRetainOnlyDeletesWhatItStaged(t *testing.T) {
	chat, sessions := layout(t)
	seed(t, chat, 600, 5*24*time.Hour, "foreign")
	stage(t, sessions, "run-mixed", "mixed")
	foreign := filepath.Join(sessions, "run-mixed", "not-ours")
	if err := os.WriteFile(foreign, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	// A staged-looking name without a tombstone is foreign too.
	if err := os.Mkdir(filepath.Join(sessions, "run-mixed", genName("untombed")), 0700); err != nil {
		t.Fatal(err)
	}
	Retain(chat, time.Now())
	if _, err := os.Lstat(foreign); err != nil {
		t.Fatal("a foreign entry was deleted", err)
	}
	if _, err := os.Lstat(filepath.Join(sessions, "run-mixed", genName("untombed"))); err != nil {
		t.Fatal("an untombstoned entry was deleted", err)
	}
	if got := count(t, chat); got != 600 {
		t.Fatal("a foreign entry must stop pruning for the start", got)
	}
}

func TestRetainRemovesALinkWithoutFollowingIt(t *testing.T) {
	chat, sessions := layout(t)
	outside := t.TempDir()
	keep := filepath.Join(outside, "keep")
	if err := os.WriteFile(keep, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	stage(t, sessions, "run-link")
	if err := os.MkdirAll(filepath.Join(sessions, "run-link"), 0700); err != nil {
		t.Fatal(err)
	}
	name := genName("linked")
	if err := os.WriteFile(filepath.Join(sessions, "pruned", name[6:]), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(sessions, "run-link", name)); err != nil {
		t.Fatal(err)
	}
	Retain(chat, time.Now())
	if _, err := os.Lstat(keep); err != nil {
		t.Fatal("the link target was followed", err)
	}
	if _, err := os.Lstat(filepath.Join(sessions, "run-link")); !os.IsNotExist(err) {
		t.Fatal("run directory with a link kept", err)
	}
}

func TestRetainBoundsCleanupByEveryEntry(t *testing.T) {
	chat, sessions := layout(t)
	stage(t, sessions, "run-big", "big")
	deep := filepath.Join(sessions, "run-big", genName("big"), "chat")
	for n := 0; n < 40; n++ {
		if err := os.WriteFile(filepath.Join(deep, fmt.Sprintf("f%d", n)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	old := maxEntries
	maxEntries = 10
	t.Cleanup(func() { maxEntries = old })
	for pass := 0; pass < 20; pass++ {
		Retain(chat, time.Now())
		if _, err := os.Lstat(filepath.Join(sessions, "run-big")); os.IsNotExist(err) {
			if pass == 0 {
				t.Fatal("one start exceeded its entry budget")
			}
			return
		}
	}
	t.Fatal("cleanup never completed across starts")
}

func TestRetainNeverFollowsASymlinkedStagingPath(t *testing.T) {
	for _, link := range []string{"retention", "sessions", "run"} {
		t.Run(link, func(t *testing.T) {
			chat, sessions := layout(t)
			state := filepath.Dir(filepath.Dir(chat))
			outside := t.TempDir()
			victim := filepath.Join(outside, "run-victim", "keep")
			if err := os.MkdirAll(victim, 0700); err != nil {
				t.Fatal(err)
			}
			seed(t, chat, 5, 40*24*time.Hour, link)
			switch link {
			case "retention":
				if err := os.Symlink(outside, filepath.Join(state, "retention")); err != nil {
					t.Fatal(err)
				}
			case "sessions":
				if err := os.MkdirAll(filepath.Dir(sessions), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, sessions); err != nil {
					t.Fatal(err)
				}
			case "run":
				if err := os.MkdirAll(sessions, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(outside, "run-victim"), filepath.Join(sessions, "run-link")); err != nil {
					t.Fatal(err)
				}
			}
			Retain(chat, time.Now())
			if _, err := os.Lstat(victim); err != nil {
				t.Fatal("deleted outside the profile", err)
			}
			if got := count(t, chat); got != 5 {
				t.Fatal("pruned through an unsafe path", got)
			}
		})
	}
}

func TestPrunedGenerationCanNeverBeCreatedAgain(t *testing.T) {
	chat, _ := layout(t)
	seed(t, chat, 3, 40*24*time.Hour, "gen")
	seed(t, chat, 1, time.Hour, "young")
	Retain(chat, time.Now())
	for n := 0; n < 3; n++ {
		sum := sha256.Sum256([]byte(fmt.Sprintf("gen-%d", n)))
		parent := filepath.Join(chat, "fresh-"+hex.EncodeToString(sum[:]))
		if _, err := os.Lstat(parent); !os.IsNotExist(err) {
			t.Fatal("not pruned", err)
		}
		if err := Create(parent); err == nil {
			t.Fatal("pruned generation recreated")
		}
	}
	young := sha256.Sum256([]byte("young-0"))
	if err := Create(filepath.Join(chat, "fresh-"+hex.EncodeToString(young[:]))); err == nil {
		t.Fatal("existing directory recreated")
	}
	fresh := sha256.Sum256([]byte("brand-new"))
	if err := Create(filepath.Join(chat, "fresh-"+hex.EncodeToString(fresh[:]))); err != nil {
		t.Fatal(err)
	}
}

func TestRetainBoundsWorkAndTreatsUnreadableTreeAsYoung(t *testing.T) {
	chat, _ := layout(t)
	seed(t, chat, 20, 40*24*time.Hour, "bound")
	oldExamined := maxExamined
	maxExamined = 7
	t.Cleanup(func() { maxExamined = oldExamined })
	Retain(chat, time.Now())
	if got := count(t, chat); got != 13 {
		t.Fatal("only the examined directories may leave", got)
	}
	maxExamined = oldExamined
	// An unreadable chat subtree is young, never the parent mtime.
	chat2, _ := layout(t)
	seed(t, chat2, 1, 40*24*time.Hour, "locked")
	sum := sha256.Sum256([]byte("locked-0"))
	locked := filepath.Join(chat2, "fresh-"+hex.EncodeToString(sum[:]))
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0700) })
	Retain(chat2, time.Now())
	if got := count(t, chat2); got != 1 {
		t.Fatal("an unreadable tree was pruned", got)
	}
}

func TestCreateFailsClosedOnAnyTombstoneState(t *testing.T) {
	for name, damage := range map[string]func(sessions string){
		"tombstone file": func(sessions string) {
			_ = os.WriteFile(filepath.Join(sessions, "pruned", genName("g")[6:]), nil, 0600)
		},
		"torn tombstone": func(sessions string) {
			_ = os.WriteFile(filepath.Join(sessions, "pruned", genName("g")[6:]), []byte("partial"), 0600)
		},
		"tombstone symlink": func(sessions string) {
			_ = os.Symlink("/nonexistent", filepath.Join(sessions, "pruned", genName("g")[6:]))
		},
		"tombstone directory": func(sessions string) { _ = os.Mkdir(filepath.Join(sessions, "pruned", genName("g")[6:]), 0700) },
		"pruned is a file": func(sessions string) {
			_ = os.Remove(filepath.Join(sessions, "pruned"))
			_ = os.WriteFile(filepath.Join(sessions, "pruned"), nil, 0600)
		},
		"pruned unreadable": func(sessions string) { _ = os.Chmod(filepath.Join(sessions, "pruned"), 0) },
		"retention is a file": func(sessions string) {
			retention := filepath.Dir(sessions)
			_ = os.RemoveAll(retention)
			_ = os.WriteFile(retention, nil, 0600)
		},
		"retention escapes by symlink": func(sessions string) {
			retention := filepath.Dir(sessions)
			outside, _ := os.MkdirTemp("", "outside")
			_ = os.RemoveAll(retention)
			_ = os.Symlink(outside, retention)
		},
	} {
		t.Run(name, func(t *testing.T) {
			chat, sessions := layout(t)
			if err := os.MkdirAll(filepath.Join(sessions, "pruned"), 0700); err != nil {
				t.Fatal(err)
			}
			damage(sessions)
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(sessions, "pruned"), 0700) })
			parent := filepath.Join(chat, genName("g"))
			if err := Create(parent); err == nil {
				t.Fatal("Create fell through to mkdir")
			}
			if _, err := os.Lstat(parent); !os.IsNotExist(err) {
				t.Fatal("directory was created", err)
			}
		})
	}
	t.Run("absent record area creates", func(t *testing.T) {
		chat, _ := layout(t)
		if err := Create(filepath.Join(chat, genName("g"))); err != nil {
			t.Fatal(err)
		}
	})
}
