//go:build darwin || linux

// Package session keeps the fresh-session directory set of the Chat journal
// bounded. Closed directories are kept 30 days. A store that still holds 512
// or more is pruned down to 384, oldest first, never below a one-day floor.
//
// A pruned directory name is recorded as a 32-byte tombstone, so a pruned
// generation can never be created again: Create refuses it exactly as the
// exclusive mkdir refuses an existing directory.
package session

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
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
	clockSlack   = 5 * time.Minute
	tombstoneLen = 32
	tombstoneCap = 4 << 20
)

// Per-start work bounds. They are variables only so tests can lower them.
var (
	// maxRemoved bounds every deletion of one start: leftover-run cleanup and
	// renames together.
	maxRemoved = 256
	// maxExamined bounds the directories whose age is read; the rest count as young.
	maxExamined = 2048
	// maxVisits bounds the tree entries visited while reading ages.
	maxVisits = 65536
)

var errPruned = errors.New("FRESH_SESSION_GENERATION_PRUNED")

func sessionName(name string) bool {
	if len(name) != 70 || !strings.HasPrefix(name, "fresh-") {
		return false
	}
	_, err := hex.DecodeString(name[6:])
	return err == nil
}

func paths(chat string) (retention, sessions, tombstones string) {
	state := filepath.Dir(filepath.Dir(chat))
	retention = filepath.Join(state, "retention")
	sessions = filepath.Join(retention, "sessions")
	return retention, sessions, filepath.Join(sessions, "pruned")
}

// Create makes one new fresh-session directory exclusively. A name that was
// pruned earlier is refused like an existing one.
func Create(parent string) error {
	name := filepath.Base(parent)
	if sessionName(name) {
		if set, ok := readTombstones(filepath.Dir(parent)); ok {
			var id [tombstoneLen]byte
			raw, _ := hex.DecodeString(name[6:])
			copy(id[:], raw)
			if _, found := set[id]; found {
				return errPruned
			}
		}
	}
	return os.Mkdir(parent, 0700)
}

// readTombstones reads the record under the chat root's profile. An absent
// record is an empty set; an unsafe or malformed one is not usable.
func readTombstones(chat string) (map[[tombstoneLen]byte]struct{}, bool) {
	_, _, path := paths(chat)
	set := map[[tombstoneLen]byte]struct{}{}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) {
		return set, true
	}
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(fd), "pruned")
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || uint32(st.Mode)&unix.S_IFMT != unix.S_IFREG || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 || st.Size > tombstoneCap || st.Size%tombstoneLen != 0 {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, tombstoneCap+1))
	if err != nil || int64(len(data)) != st.Size {
		return nil, false
	}
	for n := 0; n < len(data); n += tombstoneLen {
		var id [tombstoneLen]byte
		copy(id[:], data[n:n+tombstoneLen])
		set[id] = struct{}{}
	}
	return set, true
}

// Retain is best effort and fail-open: it returns no error, and any failure
// leaves the directory set as it was. The caller holds the exclusive
// fresh-session.claim, so every fresh-* directory is closed.
//
// Each directory leaves by one rename into <state>/retention/sessions/run-<id>
// after its tombstone is durable. The rename is the commit point. A leftover
// run directory only holds directories already removed from the original, so
// the next start deletes it, under the same per-start bound. Every path under
// the state root is checked as a real owner-private directory before anything
// is deleted; a symlink or foreign entry stops pruning and is never followed.
func Retain(chat string, now time.Time) {
	retention, sessions, tombstones := paths(chat)
	removed := 0
	if !retireRuns(retention, sessions, &removed) {
		return
	}
	known, ok := readTombstones(chat)
	if !ok || len(known) >= tombstoneCap/tombstoneLen-maxRemoved {
		return
	}
	entries, err := os.ReadDir(chat)
	if err != nil {
		return
	}
	type closed struct {
		name string
		age  time.Duration
	}
	var all []closed
	examined, visits := 0, 0
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !sessionName(name) {
			continue
		}
		var age time.Duration
		if examined < maxExamined {
			examined++
			age = sessionAge(filepath.Join(chat, name), now, &visits)
		}
		all = append(all, closed{name, age})
	}
	sort.Slice(all, func(a, b int) bool {
		if all[a].age != all[b].age {
			return all[a].age > all[b].age
		}
		return all[a].name < all[b].name
	})
	limit := maxRemoved - removed
	var selected []string
	for _, c := range all {
		if len(selected) < limit && c.age > keepAge {
			selected = append(selected, c.name)
		}
	}
	// Still at the trigger after the age rule: oldest first down to the
	// target, never younger than the floor.
	if len(all)-len(selected) >= pruneTrigger {
		for _, c := range all[len(selected):] {
			if len(all)-len(selected) <= pruneTarget || len(selected) >= limit || c.age < floorAge {
				break
			}
			selected = append(selected, c.name)
		}
	}
	if len(selected) == 0 || !privateDir(retention) || !privateDir(sessions) {
		return
	}
	if appendTombstones(tombstones, sessions, selected) != nil {
		return
	}
	run := filepath.Join(sessions, "run-"+randomHex(8))
	if unix.Mkdir(run, 0700) != nil || syncDir(sessions) != nil {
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
	// The next start removes the run directory under its own bound.
}

func appendTombstones(path, sessions string, names []string) error {
	buf := make([]byte, 0, len(names)*tombstoneLen)
	for _, name := range names {
		raw, err := hex.DecodeString(name[6:])
		if err != nil || len(raw) != tombstoneLen {
			return errors.New("invalid name")
		}
		buf = append(buf, raw...)
	}
	fd, err := unix.Open(path, unix.O_WRONLY|unix.O_APPEND|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "pruned")
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || uint32(st.Mode)&unix.S_IFMT != unix.S_IFREG || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 || st.Size%tombstoneLen != 0 || st.Size+int64(len(buf)) > tombstoneCap {
		return errors.Join(errors.New("unsafe record"), f.Close())
	}
	if n, err := f.Write(buf); err != nil || n != len(buf) {
		return errors.Join(errors.New("short write"), err, f.Close())
	}
	if err := f.Sync(); err != nil {
		return errors.Join(err, f.Close())
	}
	return errors.Join(f.Close(), syncDir(sessions))
}

// retireRuns deletes leftover run directories, counting every top-level
// removal against the per-start bound. It reports false when pruning must not
// continue: an unsafe path, a failure, or an exhausted bound.
func retireRuns(retention, sessions string, removed *int) bool {
	for _, dir := range []string{retention, sessions} {
		var st unix.Stat_t
		if err := unix.Lstat(dir, &st); err != nil {
			if errors.Is(err, unix.ENOENT) {
				return true
			}
			return false
		}
		if !ownedPrivateDir(dir) {
			return false
		}
	}
	entries, err := os.ReadDir(sessions)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "run-") {
			continue
		}
		run := filepath.Join(sessions, entry.Name())
		if !entry.IsDir() || !ownedPrivateDir(run) {
			return false
		}
		inside, err := os.ReadDir(run)
		if err != nil {
			return false
		}
		for _, item := range inside {
			if *removed >= maxRemoved {
				return false
			}
			*removed++
			if os.RemoveAll(filepath.Join(run, item.Name())) != nil {
				return false
			}
		}
		if os.Remove(run) != nil {
			return false
		}
	}
	return true
}

// sessionAge is now minus the newest mtime in <dir>/chat, or the directory's
// own mtime when chat is absent. Anything unreadable, future-dated or over the
// visit budget is young (age 0); the parent mtime never stands in for a chat
// tree that could not be read.
func sessionAge(dir string, now time.Time, visits *int) time.Duration {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return 0
	}
	newest := info.ModTime()
	chat := filepath.Join(dir, "chat")
	if _, err := os.Lstat(chat); err == nil {
		over := errors.New("limit")
		walk := filepath.WalkDir(chat, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if *visits++; *visits > maxVisits {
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
			return 0
		}
	} else if !errors.Is(err, unix.ENOENT) {
		return 0
	}
	if newest.After(now.Add(clockSlack)) {
		return 0
	}
	if age := now.Sub(newest); age > 0 {
		return age
	}
	return 0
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
