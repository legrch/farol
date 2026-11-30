//go:build darwin || linux

// Package session keeps the fresh-session directory set of the Chat journal
// bounded. Closed directories are kept 30 days. A store that still holds 512
// or more is pruned down to 384, oldest first, never below a one-day floor.
//
// A pruned directory name is recorded as one empty tombstone file per
// generation under <state>/retention/sessions/pruned, so a pruned generation
// can never be created again: Create refuses it exactly as the exclusive mkdir
// refuses an existing directory, and fails closed on anything it cannot read.
//
// Every deletion goes through an os.Root, which never follows a path out of
// its root, and only removes entries this package staged.
package session

import (
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"crypto/rand"

	"golang.org/x/sys/unix"
)

const (
	keepAge      = 30 * 24 * time.Hour
	floorAge     = 24 * time.Hour
	pruneTrigger = 512
	pruneTarget  = 384
	clockSlack   = 5 * time.Minute
	batchSize    = 64
	maxDepth     = 64
	maxRunNames  = 1024
	maxScanNames = 8192
)

// Per-start work bounds. They are variables only so tests can lower them.
var (
	// maxRenames bounds the directories moved out in one start.
	maxRenames = 256
	// maxEntries bounds every entry visited or removed by leftover cleanup,
	// empty run directories included.
	maxEntries = 65536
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

// Create makes one new fresh-session directory exclusively. A name that was
// pruned earlier is refused like an existing one. The refusal is closed: a
// tombstone that exists in any form, or a record area that cannot be read, is
// a refusal, never a fall-through to mkdir.
func Create(parent string) error {
	name := filepath.Base(parent)
	if !sessionName(name) {
		return os.Mkdir(parent, 0700)
	}
	state := filepath.Dir(filepath.Dir(filepath.Dir(parent)))
	root, err := os.OpenRoot(state)
	if err != nil {
		return errPruned
	}
	defer root.Close()
	_, err = root.Lstat(filepath.Join("retention", "sessions", "pruned", name[6:]))
	switch {
	case err == nil:
		return errPruned
	case errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
		return os.Mkdir(parent, 0700)
	default:
		return errPruned
	}
}

func privateDirInfo(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.IsDir() && info.Mode()&fs.ModeSymlink == 0 && st.Uid == uint32(os.Geteuid()) && info.Mode().Perm()&0o077 == 0
}

// lstatDir reports whether name under root is a real owner-private directory.
// A missing name is (false, nil); anything unusual is an error.
func lstatDir(root *os.Root, name string) (bool, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !privateDirInfo(info) {
		return false, errors.New("unsafe directory")
	}
	return true, nil
}

// openStaging opens retention/sessions below the state root without creating
// anything. It returns nil, nil when the area does not exist yet.
func openStaging(state *os.Root) (*os.Root, error) {
	for _, name := range []string{"retention", filepath.Join("retention", "sessions")} {
		ok, err := lstatDir(state, name)
		if err != nil || !ok {
			return nil, err
		}
	}
	return state.OpenRoot(filepath.Join("retention", "sessions"))
}

// ensureStaging creates retention, retention/sessions and sessions/pruned as
// private directories, syncing each parent after each creation.
func ensureStaging(state *os.Root, stateDir string) (*os.Root, error) {
	chain := []struct{ name, parent string }{
		{"retention", stateDir},
		{filepath.Join("retention", "sessions"), filepath.Join(stateDir, "retention")},
		{filepath.Join("retention", "sessions", "pruned"), filepath.Join(stateDir, "retention", "sessions")},
	}
	for _, link := range chain {
		ok, err := lstatDir(state, link.name)
		if err != nil {
			return nil, err
		}
		if ok {
			continue
		}
		if err := state.Mkdir(link.name, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		if ok, err := lstatDir(state, link.name); err != nil || !ok {
			return nil, errors.Join(errors.New("staging unavailable"), err)
		}
		if err := syncPath(link.parent); err != nil {
			return nil, err
		}
	}
	return state.OpenRoot(filepath.Join("retention", "sessions"))
}

// Retain is best effort and fail-open: it returns no error, and any failure
// leaves the directory set as it was. The caller holds the exclusive
// fresh-session.claim, so every fresh-* directory is closed.
//
// Each directory leaves by one rename into <state>/retention/sessions/run-<id>
// after its tombstone is durable. The rename is the commit point. A leftover
// run directory only holds directories already removed from the original, so
// the next start deletes it, under one entry budget, and only entries that
// carry a tombstone.
func Retain(chat string, now time.Time) {
	stateDir := filepath.Dir(filepath.Dir(chat))
	state, err := os.OpenRoot(stateDir)
	if err != nil {
		return
	}
	defer state.Close()
	staging, err := openStaging(state)
	if err != nil {
		return
	}
	if staging != nil {
		budget := maxEntries
		ok := retireRuns(staging, &budget)
		staging.Close()
		if !ok {
			return
		}
	}
	names, ok := scanChat(chat)
	if !ok {
		return
	}
	type closed struct {
		name string
		age  time.Duration
	}
	var all []closed
	examined, visits := 0, 0
	for _, name := range names {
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
	var selected []string
	for _, c := range all {
		if len(selected) < maxRenames && c.age > keepAge {
			selected = append(selected, c.name)
		}
	}
	// Still at the trigger after the age rule: oldest first down to the
	// target, never younger than the floor.
	if len(all)-len(selected) >= pruneTrigger {
		for _, c := range all[len(selected):] {
			if len(all)-len(selected) <= pruneTarget || len(selected) >= maxRenames || c.age < floorAge {
				break
			}
			selected = append(selected, c.name)
		}
	}
	if len(selected) == 0 {
		return
	}
	staging, err = ensureStaging(state, stateDir)
	if err != nil {
		return
	}
	defer staging.Close()
	if writeTombstones(staging, selected) != nil {
		return
	}
	runName := "run-" + randomHex(8)
	if staging.Mkdir(runName, 0700) != nil {
		return
	}
	run, err := staging.Open(runName)
	if err != nil {
		return
	}
	defer run.Close()
	if info, err := run.Stat(); err != nil || !privateDirInfo(info) {
		return
	}
	chatDir, err := os.OpenFile(chat, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return
	}
	defer chatDir.Close()
	for _, name := range selected {
		if unix.Renameat(int(chatDir.Fd()), name, int(run.Fd()), name) != nil {
			break
		}
	}
	if chatDir.Sync() != nil || run.Sync() != nil {
		return
	}
	// The next start removes the run directory under its own bound.
}

// scanChat lists the real fresh-session directories in bounded batches.
func scanChat(chat string) ([]string, bool) {
	dir, err := os.Open(chat)
	if err != nil {
		return nil, false
	}
	defer dir.Close()
	var names []string
	scanned := 0
	for scanned < maxScanNames {
		batch, err := dir.ReadDir(batchSize)
		for _, entry := range batch {
			scanned++
			if entry.IsDir() && sessionName(entry.Name()) {
				names = append(names, entry.Name())
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, false
		}
	}
	return names, true
}

// writeTombstones records every name as its own file, created exclusively and
// synced, then syncs the directory. A torn write can damage only its own file,
// and a damaged tombstone still refuses its generation.
func writeTombstones(staging *os.Root, names []string) error {
	for _, name := range names {
		path := filepath.Join("pruned", name[6:])
		f, err := staging.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, fs.ErrExist) {
			if info, e := staging.Lstat(path); e == nil && info.Mode().IsRegular() {
				continue
			}
			return err
		}
		if err != nil {
			return err
		}
		if err := errors.Join(f.Sync(), f.Close()); err != nil {
			return err
		}
	}
	dir, err := staging.Open("pruned")
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close(), syncRoot(staging))
}

func batchNames(root *os.Root) ([]string, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(batchSize)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names, nil
}

// retireRuns deletes leftover run directories through the staging root. Every
// visited or removed entry counts against budget; it reports false when
// pruning must not continue: an unsafe or foreign entry, a failure, or an
// exhausted budget.
func retireRuns(staging *os.Root, budget *int) bool {
	dir, err := staging.Open(".")
	if err != nil {
		return false
	}
	var runs []string
	for scanned := 0; scanned < maxRunNames; {
		batch, err := dir.ReadDir(batchSize)
		for _, entry := range batch {
			scanned++
			if strings.HasPrefix(entry.Name(), "run-") {
				runs = append(runs, entry.Name())
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			_ = dir.Close()
			return false
		}
	}
	_ = dir.Close()
	for _, name := range runs {
		if *budget <= 0 {
			return false
		}
		*budget--
		if ok, err := lstatDir(staging, name); err != nil || !ok {
			return false
		}
		run, err := staging.OpenRoot(name)
		if err != nil {
			return false
		}
		for {
			children, err := batchNames(run)
			if err != nil {
				run.Close()
				return false
			}
			if len(children) == 0 {
				break
			}
			for _, child := range children {
				// Only what was staged: a generation name with its tombstone.
				if !sessionName(child) {
					run.Close()
					return false
				}
				if info, err := staging.Lstat(filepath.Join("pruned", child[6:])); err != nil || !info.Mode().IsRegular() {
					run.Close()
					return false
				}
				if !removeTree(run, child, budget, 0) {
					run.Close()
					return false
				}
			}
		}
		run.Close()
		if *budget <= 0 {
			return false
		}
		*budget--
		if staging.Remove(name) != nil {
			return false
		}
	}
	return true
}

// removeTree removes name below root, counting every entry against budget.
// It never leaves root: a symlink is removed as a link, never followed.
func removeTree(root *os.Root, name string, budget *int, depth int) bool {
	if *budget <= 0 || depth > maxDepth {
		return false
	}
	*budget--
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	if !info.IsDir() {
		return root.Remove(name) == nil
	}
	sub, err := root.OpenRoot(name)
	if err != nil {
		return false
	}
	for {
		children, err := batchNames(sub)
		if err != nil {
			sub.Close()
			return false
		}
		if len(children) == 0 {
			break
		}
		for _, child := range children {
			if !removeTree(sub, child, budget, depth+1) {
				sub.Close()
				return false
			}
		}
	}
	sub.Close()
	return root.Remove(name) == nil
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
	} else if !errors.Is(err, fs.ErrNotExist) {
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

func syncPath(path string) error {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "session-retention")
	return errors.Join(f.Sync(), f.Close())
}

func syncRoot(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format("150405.000000000")))
	}
	return hex.EncodeToString(b)
}
