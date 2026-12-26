package install

import (
	"context"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Profile inspects the production profile behind an empty slot. The zero
// value asks ps whether the retained update helper has exited, and trusts no
// publisher.
type Profile struct {
	// Pin is the publisher of this build.
	Pin signature.Pin
	// exited replaces the ps observation in this package's tests only.
	exited func(context.Context, int) bool
}

// lease is the profile's promotion lease. The replacement owner holds it
// before publishing installed-replacement.pending; holding the same inode
// through placement keeps a marker from appearing between the last profile
// check and the namespace move.
type lease struct {
	file     *os.File
	path     string
	identity os.FileInfo
}

// Acquire takes the promotion lease without waiting. An absent profile has
// no lease and returns nil.
func (Profile) Acquire(profile string) (client.InstallLease, error) {
	refuse := func() (client.InstallLease, error) {
		return nil, installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	if pathAbsent(profile) {
		return nil, nil
	}
	if _, err := privateIdentity(profile); err != nil {
		return refuse()
	}
	state := filepath.Join(profile, "farol-state")
	// A first start that refused its own placement leaves no state and so no
	// lease to hold.
	if pathAbsent(state) {
		if _, never := neverUpdated(profile); never {
			return nil, nil
		}
	}
	if _, err := privateIdentity(state); err != nil {
		return refuse()
	}
	path := filepath.Join(state, "promotion.lease")
	before, err := os.Lstat(path)
	if err != nil || !promotionLeaseInfo(before) {
		return refuse()
	}
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return refuse()
	}
	file := os.NewFile(uintptr(fd), path)
	opened, err := file.Stat()
	if err != nil || !os.SameFile(before, opened) || !promotionLeaseInfo(opened) {
		file.Close()
		return refuse()
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		return refuse()
	}
	held := &lease{file: file, path: path, identity: before}
	if held.Recheck() != nil {
		file.Close()
		return refuse()
	}
	return held, nil
}

func promotionLeaseInfo(info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && st.Nlink == 1
}

// Recheck refuses when the named lease is no longer the held private file.
func (l *lease) Recheck() error {
	current, err := os.Lstat(l.path)
	if err != nil || !os.SameFile(l.identity, current) || !promotionLeaseInfo(current) {
		return installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	return nil
}

// Close releases the lease.
func (l *lease) Close() error { return l.file.Close() }

// executionCache is where the running app keeps a private copy of its own
// image. Its one writer is the app's snapshot (apps/desktop/update/execution.ts),
// which records nothing about an update.
const executionCache = "installed-execution"

// neverUpdated reports a profile whose installed-updates is a private directory
// with no update evidence in it and no quarantined predecessor beside it. Every
// update, repair and adoption writes there, so none ever ran; a first start
// makes the directory before it can refuse a damaged placement. The image cache
// is no such evidence. The returned identity is the cache's, empty without one.
func neverUpdated(profile string) (string, bool) {
	root := filepath.Join(profile, "installed-updates")
	if _, err := privateIdentity(root); err != nil {
		return "", false
	}
	inside, err := os.ReadDir(root)
	if err != nil || len(inside) > 1 {
		return "", false
	}
	cache := ""
	if len(inside) == 1 {
		if inside[0].Name() != executionCache {
			return "", false
		}
		cache, err = privateIdentity(filepath.Join(root, executionCache))
		if err != nil {
			return "", false
		}
	}
	beside, err := os.ReadDir(profile)
	if err != nil {
		return "", false
	}
	for _, entry := range beside {
		if strings.HasPrefix(entry.Name(), "installed-updates-") {
			return "", false
		}
	}
	return cache, true
}

// Inspect observes the profile behind the empty slot for the candidate: no
// repair or receipt sidecar and no unfinished replacement, then a fresh
// (absent) profile, one where no update ever ran, or a completed retained
// update the candidate supersedes with its exact journal, slot binding and
// adoption record. Every refusal is INSTALL_FRESH_STATE_UNCONFIRMED.
func (p Profile) Inspect(ctx context.Context, profile, installed string, candidate installdomain.Manifest) (installdomain.ProfileState, error) {
	exited := p.exited
	if exited == nil {
		exited = helperExited
	}
	refuse := func() (installdomain.ProfileState, error) {
		return installdomain.ProfileState{}, installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	for _, path := range []string{installed + ".receipt.json", installed + ".repair.json", filepath.Join(filepath.Dir(installed), ".farol-closed-repair.json")} {
		if !pathAbsent(path) {
			return refuse()
		}
	}
	if !pathAbsent(filepath.Join(profile, "farol-state", "installed-replacement.pending")) {
		return refuse()
	}
	if pathAbsent(profile) {
		return installdomain.ProfileState{Fresh: true}, nil
	}
	profileID, err := privateIdentity(profile)
	if err != nil {
		return refuse()
	}
	root := filepath.Join(profile, "installed-updates")
	rootID, err := privateIdentity(root)
	if err != nil {
		return refuse()
	}
	if cache, never := neverUpdated(profile); never {
		return installdomain.ProfileState{Fingerprint: installdomain.Fingerprint([]byte(profileID), []byte(rootID), []byte("never updated"), []byte(cache))}, nil
	}
	for _, name := range []string{"ready.json", "restore-pending.json", "download-pending.json", "package-cleanup-pending.json"} {
		if !pathAbsent(filepath.Join(root, name)) {
			return refuse()
		}
	}
	savedBytes, err := privateFile(filepath.Join(root, "last-update.json"), 65536)
	if err != nil {
		return refuse()
	}
	saved, ok := installdomain.ParseSaved(savedBytes, p.Pin)
	if !ok || !exited(ctx, saved.Helper.PID) || !installdomain.CandidateAdmitted(saved, candidate) {
		return refuse()
	}
	opDir := filepath.Join(root, saved.Operation.ID)
	opID, err := privateIdentity(opDir)
	if err != nil {
		return refuse()
	}
	journalBytes, err := privateFile(filepath.Join(opDir, "journal.json"), 65536)
	if err != nil || !installdomain.JournalAdmitted(journalBytes, saved) {
		return refuse()
	}
	bindingBytes, err := privateFile(filepath.Join(opDir, "slot-binding.json"), 8192)
	if err != nil || !installdomain.BindingAdmitted(bindingBytes, saved) {
		return refuse()
	}
	adopted, adoptedErr := optionalFile(filepath.Join(root, installdomain.BaselineFile))
	published, publishedErr := optionalFile(filepath.Join(root, installdomain.PublisherFile))
	records := installdomain.SignedRecords{Baseline: adopted, Publisher: published}
	if adoptedErr != nil || publishedErr != nil ||
		records.Judge(p.Pin, installdomain.SignedPlace{Slot: installed, Profile: profile}, candidate) != "" ||
		(records.Unsigned() || candidate.TeamID == "" && adopted.Present) && !installdomain.AdoptedBaseline(adopted.Data, profile, candidate) {
		return refuse()
	}
	for _, item := range []struct{ path, identity string }{{profile, profileID}, {root, rootID}, {opDir, opID}} {
		again, err := privateIdentity(item.path)
		if err != nil || again != item.identity {
			return refuse()
		}
	}
	// A second observation at the native fence must see the same selected
	// directories and exact relevant records, not merely another valid profile.
	return installdomain.ProfileState{Fingerprint: installdomain.Fingerprint([]byte(profileID), []byte(rootID), []byte(opID), savedBytes, journalBytes, bindingBytes, observed(adopted), observed(published))}, nil
}

// optionalFile is a record of the publisher, or its absence.
func optionalFile(path string) (installdomain.SignedFile, error) {
	if pathAbsent(path) {
		return installdomain.SignedFile{}, nil
	}
	data, err := privateFile(path, 65536)
	return installdomain.SignedFile{Present: true, Data: data}, err
}

// observed is what a fingerprint holds of a record.
func observed(file installdomain.SignedFile) []byte {
	if !file.Present {
		return []byte("absent")
	}
	return file.Data
}

func pathAbsent(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, os.ErrNotExist)
}

// privateIdentity is a private directory's canonical identity; a link in the
// path or any other directory is refused.
func privateIdentity(path string) (string, error) {
	if privateDirectory(path) != nil {
		return "", installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path {
		return "", installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	return fmt.Sprintf("%d:%d:%d:%d", st.Dev, st.Ino, st.Uid, info.Mode().Perm()), nil
}

// privateFile reads a private, singly linked regular file of this user that
// stays the same file, size and mode while it is read.
func privateFile(path string, maximum int64) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm() != 0600 || before.Size() > maximum {
		return nil, installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	st, ok := before.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 {
		return nil, installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return nil, installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	openedStat, openedOK := opened.Sys().(*syscall.Stat_t)
	if !openedOK || openedStat.Nlink != 1 {
		return nil, installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	data, err := limit.Read(f, maximum)
	if err != nil {
		return nil, installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	after, afterErr := f.Stat()
	named, namedErr := os.Lstat(path)
	if afterErr != nil || namedErr != nil || !os.SameFile(before, after) || !os.SameFile(before, named) || after.Size() != before.Size() || named.Size() != before.Size() {
		return nil, installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	afterStat, afterOK := after.Sys().(*syscall.Stat_t)
	namedStat, namedOK := named.Sys().(*syscall.Stat_t)
	if !afterOK || !namedOK || afterStat.Nlink != 1 || namedStat.Nlink != 1 || afterStat.Uid != st.Uid || namedStat.Uid != st.Uid || after.Mode() != before.Mode() || named.Mode() != before.Mode() {
		return nil, installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	return data, nil
}

// helperExited asks ps whether the helper process no longer exists.
func helperExited(ctx context.Context, pid int) bool {
	if pid < 2 {
		return false
	}
	output, err := exec.CommandContext(ctx, "/bin/ps", "-p", strconv.Itoa(pid), "-o", "lstart=").CombinedOutput()
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1 && len(output) == 0
}
