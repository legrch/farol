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
		"under the trigger nothing goes":    {511, 511, 40 * 24 * time.Hour * 1},
		"inside the one-day floor":          {600, 600, 12 * time.Hour},
		"older than 30 days goes":           {512, 512 - 256, 31 * 24 * time.Hour},
		"over the trigger goes to 384":      {600, 384, 5 * 24 * time.Hour},
		"29 days is kept below the trigger": {100, 100, 29 * 24 * time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			chat, sessions := layout(t)
			seed(t, chat, tc.count, tc.age, name)
			Retain(chat, time.Now())
			// "under the trigger" keeps everything whatever its age.
			if got := count(t, chat); got != tc.left {
				t.Fatalf("left %d, want %d", got, tc.left)
			}
			if left, err := os.ReadDir(sessions); err == nil && len(left) != 0 {
				t.Fatal("run directory left behind", left)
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

func TestRetainFailsOpenAndRecoversStrayRuns(t *testing.T) {
	chat, sessions := layout(t)
	seed(t, chat, 600, 5*24*time.Hour, "fail")
	if err := os.MkdirAll(filepath.Join(sessions, "run-crashed", "fresh-x"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sessions, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sessions, 0700) })
	Retain(chat, time.Now())
	if got := count(t, chat); got != 600 {
		t.Fatal("a failed stage changed the directories", got)
	}
	if err := os.Chmod(sessions, 0700); err != nil {
		t.Fatal(err)
	}
	Retain(chat, time.Now())
	if _, err := os.Lstat(filepath.Join(sessions, "run-crashed")); !os.IsNotExist(err) {
		t.Fatal("stray run directory kept", err)
	}
	if got := count(t, chat); got != 384 {
		t.Fatal("pruning did not resume", got)
	}
}
