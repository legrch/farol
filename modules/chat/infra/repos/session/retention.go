//go:build darwin || linux

// Package session keeps the fresh-session directory set of the Chat journal
// bounded. Closed directories are kept 30 days. A store that still holds 512
// or more is pruned down to 384, oldest first, never below a one-day floor.
package session

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	keepAge      = 30 * 24 * time.Hour
	floorAge     = 24 * time.Hour
	pruneTrigger = 512
	pruneTarget  = 384
	pruneBatch   = 256
	clockSlack   = 5 * time.Minute
	walkLimit    = 4096
)

func sessionName(name string) bool { return len(name) == 70 && strings.HasPrefix(name, "fresh-") }

// Retain is best effort and fail-open: it returns no error, and
// any failure leaves the directory set as it was. The caller holds the
// exclusive fresh-session.claim, so every fresh-* directory is closed.
//
// Each directory leaves by one rename into <state>/retention/sessions/run-<id>.
// The rename is the commit point. A leftover run directory only holds
// directories already removed from the original, so the next start deletes it
// wholesale, with no plan file, and a stray one never blocks anything.
func Retain(chat string, now time.Time) {
	state := filepath.Dir(filepath.Dir(chat))
	sessions := filepath.Join(state, "retention", "sessions")
	retireRuns(sessions)
	entries, err := os.ReadDir(chat)
	if err != nil {
		return
	}
	type closed struct {
		name string
		age  time.Duration
	}
	var all []closed
	for _, entry := range entries {
		if name := entry.Name(); sessionName(name) {
			// Unreadable or unusual: kept, counted as young.
			age, _ := sessionAge(filepath.Join(chat, name), now)
			all = append(all, closed{name, age})
		}
	}
	if len(all) < pruneTrigger {
		return
	}
	sort.Slice(all, func(a, b int) bool {
		if all[a].age != all[b].age {
			return all[a].age > all[b].age
		}
		return all[a].name < all[b].name
	})
	var selected []string
	for _, c := range all {
		if len(selected) < pruneBatch && c.age > keepAge {
			selected = append(selected, c.name)
		}
	}
	// Still at the trigger after the age rule: oldest first down to the
	// target, never younger than the floor.
	if len(all)-len(selected) >= pruneTrigger {
		for _, c := range all[len(selected):] {
			if len(all)-len(selected) <= pruneTarget || len(selected) >= pruneBatch || c.age < floorAge {
				break
			}
			selected = append(selected, c.name)
		}
	}
	if len(selected) == 0 {
		return
	}
	run := filepath.Join(sessions, "run-"+randomHex(8))
	if !privateDir(filepath.Dir(sessions)) || !privateDir(sessions) || unix.Mkdir(run, 0700) != nil {
		return
	}
	if syncDir(sessions) != nil {
		_ = os.RemoveAll(run)
		return
	}
	for _, name := range selected {
		if os.Rename(filepath.Join(chat, name), filepath.Join(run, name)) != nil {
			break
		}
	}
	if syncDir(chat) != nil || syncDir(run) != nil {
		return
	}
	_ = os.RemoveAll(run)
	_ = syncDir(sessions)
}

func retireRuns(sessions string) {
	if !ownedPrivateDir(sessions) {
		return
	}
	entries, err := os.ReadDir(sessions)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "run-") && entry.Type()&fs.ModeSymlink == 0 {
			_ = os.RemoveAll(filepath.Join(sessions, entry.Name()))
		}
	}
}

// sessionAge is trusted now minus the newest mtime in <dir>/chat, or the
// directory's own mtime when initialization failed before chat existed. An
// mtime far in the future, or an unreadable or oversized tree, is not usable
// and the directory is treated as young.
func sessionAge(dir string, now time.Time) (time.Duration, bool) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return 0, false
	}
	newest := info.ModTime()
	chat := filepath.Join(dir, "chat")
	if _, err := os.Lstat(chat); err == nil {
		visited := 0
		over := errors.New("limit")
		walk := filepath.WalkDir(chat, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if visited++; visited > walkLimit {
				return over
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if info.ModTime().After(newest) {
				newest = info.ModTime()
			}
			return nil
		})
		if walk != nil {
			return 0, false
		}
	}
	if newest.After(now.Add(clockSlack)) {
		return 0, false
	}
	if age := now.Sub(newest); age > 0 {
		return age, true
	}
	return 0, true
}

func ownedPrivateDir(path string) bool {
	var st unix.Stat_t
	return unix.Lstat(path, &st) == nil && uint32(st.Mode)&unix.S_IFMT == unix.S_IFDIR && st.Uid == uint32(os.Geteuid()) && uint32(st.Mode)&0o077 == 0
}

// privateDir creates one private directory level when it is absent.
func privateDir(path string) bool {
	if err := unix.Mkdir(path, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
		return false
	}
	return ownedPrivateDir(path)
}

func syncDir(path string) error {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "session-retention")
	err = f.Sync()
	return errors.Join(err, f.Close())
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format("150405.000000000")))
	}
	return hex.EncodeToString(b)
}
