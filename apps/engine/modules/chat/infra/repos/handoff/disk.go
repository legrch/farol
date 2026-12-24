//go:build darwin || linux

package handoff

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/native/fresh"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
)

const claimName = "chat-handoff.claim"
const unknownName = "chat-handoff.unknown"

// scanBatch bounds the memory of a directory scan, not its length.
const scanBatch = 256

type disk struct {
	roots                          Roots
	parent, dir, claim             int
	parentMeta, dirMeta, claimMeta unix.Stat_t
	closed                         bool
	closeErr                       error
	poisonAttempted                bool
	poisonErr                      error
	// batch returns the next names of a directory scan. Tests replace it to
	// choose the batch a name arrives in and to fail a scan midway.
	batch func(*os.File, int) ([]string, error)
}

func qualified(s unix.Stat_t, r journal.Root) bool {
	return descriptor.Private(s, unix.S_IFDIR, 0700, r.OwnerUID) && uint64(s.Dev) == r.Device && uint64(s.Ino) == r.Inode && r.Device != 0 && r.Inode != 0
}
func openDisk(ctx context.Context, roots Roots) (storage, error) {
	uid := uint32(os.Geteuid())
	if roots.Rules == nil || roots.ProfileID == "" || len(roots.ProfileID) > 120 || roots.Parent.Identity.OwnerUID != uid || roots.Chat.Identity.OwnerUID != uid || roots.Parent.Identity == roots.Chat.Identity || roots.Parent.Identity.Device != roots.Chat.Identity.Device || !filepath.IsAbs(roots.Parent.Path) || filepath.Clean(roots.Parent.Path) != roots.Parent.Path || roots.Chat.Path != filepath.Join(roots.Parent.Path, "chat") {
		return nil, fail(Invalid, false)
	}
	// Boot additionally qualifies the full ancestor chain. Here no symlink in the
	// supplied spelling may be normalized into the selected root.
	canonical, err := filepath.EvalSymlinks(roots.Parent.Path)
	if err != nil || canonical != roots.Parent.Path {
		return nil, fail(Refused, false)
	}
	d := &disk{roots: roots, parent: -1, dir: -1, claim: -1, batch: (*os.File).Readdirnames}
	failure := func(c Code) (storage, error) {
		if d.close() != nil {
			return nil, fail(Unknown, true)
		}
		return nil, fail(c, c == Unknown)
	}
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	d.parent, err = unix.Open(roots.Parent.Path, flags, 0)
	if err != nil {
		return failure(Refused)
	}
	d.parentMeta, err = descriptor.Stat(d.parent)
	if err != nil || !qualified(d.parentMeta, roots.Parent.Identity) {
		return failure(Refused)
	}
	d.dir, err = unix.Openat(d.parent, "chat", flags, 0)
	if err != nil {
		return failure(Refused)
	}
	d.dirMeta, err = descriptor.Stat(d.dir)
	if err != nil || !qualified(d.dirMeta, roots.Chat.Identity) {
		return failure(Refused)
	}
	if ctx.Err() != nil {
		return failure(Cancelled)
	}
	// Before the first create: a fresh session owns the whole root. The lock goes
	// with d.dir, which close releases after the claim.
	if err := fresh.Share(ctx, d.dir); err != nil {
		// As below: evidence outranks an unobtained claim.
		if d.unresolved() {
			return failure(Unknown)
		}
		if ctx.Err() != nil {
			return failure(Cancelled)
		}
		return failure(Refused)
	}
	// The permanent lock is created only on a never-used root. Existing claims are
	// opened as-is; no replacement, mode repair, stale cleanup or unlink occurs.
	cf := unix.O_RDWR | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
	// Positive evidence of an unresolved publication outranks a claim that is
	// missing or unusable: such a store is unknown, never merely refused. Under
	// a held claim only the fence is evidence: a step with one of its files may
	// be its live owner's publication in progress.
	unclaimed := func() (storage, error) {
		if d.unresolved() {
			return failure(Unknown)
		}
		return failure(Refused)
	}
	var namedClaim unix.Stat_t
	if e := unix.Fstatat(d.dir, claimName, &namedClaim, unix.AT_SYMLINK_NOFOLLOW); errors.Is(e, unix.ENOENT) {
		if err := d.inventory(ctx, 1); err != nil && ctx.Err() == nil {
			return unclaimed()
		}
		// A cancelled scan proves nothing, so it never creates the claim.
		if ctx.Err() != nil {
			if d.unresolved() {
				return failure(Unknown)
			}
			return failure(Cancelled)
		}
	} else if e != nil {
		return unclaimed()
	}
	d.claim, err = unix.Openat(d.dir, claimName, cf|unix.O_CREAT|unix.O_EXCL, 0600)
	if errors.Is(err, unix.EEXIST) {
		d.claim, err = unix.Openat(d.dir, claimName, cf, 0)
	}
	if err != nil {
		return unclaimed()
	}
	d.claimMeta, err = descriptor.Stat(d.claim)
	if err != nil || !descriptor.Private(d.claimMeta, unix.S_IFREG, 0600, uid) {
		return unclaimed()
	}
	if descriptor.Flock(ctx, d.claim, unix.LOCK_EX) != nil {
		if d.fenced() {
			return failure(Unknown)
		}
		return failure(Refused)
	}
	if unix.Fsync(d.claim) != nil || unix.Fsync(d.dir) != nil || d.check() != nil || ctx.Err() != nil {
		return failure(Unknown)
	}
	return d, nil
}
func (d *disk) check() error {
	if d.closed || d.parent < 0 || d.dir < 0 || d.claim < 0 {
		return fail(Unavailable, false)
	}
	var named, up unix.Stat_t
	p, e := descriptor.Stat(d.parent)
	if e != nil || !descriptor.Same(p, d.parentMeta) || !qualified(p, d.roots.Parent.Identity) || unix.Lstat(d.roots.Parent.Path, &named) != nil || !descriptor.Same(named, p) || !qualified(named, d.roots.Parent.Identity) {
		return fail(Refused, false)
	}
	c, e := descriptor.Stat(d.dir)
	if e != nil || !descriptor.Same(c, d.dirMeta) || !qualified(c, d.roots.Chat.Identity) || unix.Fstatat(d.parent, "chat", &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(named, c) || !qualified(named, d.roots.Chat.Identity) || unix.Fstatat(d.dir, "..", &up, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(up, p) {
		return fail(Refused, false)
	}
	claim, e := descriptor.Stat(d.claim)
	if e != nil || !descriptor.Same(claim, d.claimMeta) || !descriptor.Private(claim, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) || unix.Fstatat(d.dir, claimName, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(named, claim) || !descriptor.Private(named, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) {
		return fail(Refused, false)
	}
	canonical, e := filepath.EvalSymlinks(d.roots.Parent.Path)
	if e != nil || canonical != d.roots.Parent.Path {
		return fail(Refused, false)
	}
	if err := unix.Fstatat(d.dir, unknownName, &named, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return fail(Unknown, true)
	} else if !errors.Is(err, unix.ENOENT) {
		return fail(Unknown, true)
	}
	return nil
}
func stepName(index int, kind string) string { return fmt.Sprintf("chat-handoff-%04d.%s", index, kind) }
func (d *disk) readFile(name string, maximum int) ([]byte, bool, error) {
	fd, err := unix.Openat(d.dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fail(Refused, false)
	}
	f := os.NewFile(uintptr(fd), name)
	before, err := descriptor.Stat(fd)
	if err != nil || !descriptor.Private(before, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) || before.Size < 1 || before.Size > int64(maximum) {
		f.Close()
		return nil, false, fail(Unknown, true)
	}
	raw, err := limit.Read(f, int64(maximum))
	after, se := descriptor.Stat(fd)
	var named unix.Stat_t
	ok := err == nil && se == nil && descriptor.Stable(before, after) && unix.Fstatat(d.dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) == nil && descriptor.Stable(named, after)
	closed := f.Close()
	if !ok || closed != nil {
		return nil, false, fail(Unknown, true)
	}
	return raw, true, nil
}
func (d *disk) read(ctx context.Context, index int) ([]byte, bool, error) {
	if ctx.Err() != nil || d.check() != nil {
		return nil, false, fail(Unknown, true)
	}
	raw, attempt, err := d.readFile(stepName(index, "attempt"), maxBytes)
	if err != nil {
		return nil, false, err
	}
	committed, commit, err := d.readFile(stepName(index, "commit"), 64)
	if err != nil {
		return nil, false, err
	}
	if !attempt && !commit {
		if d.inventory(ctx, index) != nil {
			return nil, false, fail(Unknown, true)
		}
		return nil, false, nil
	}
	if !attempt || !commit {
		return nil, false, fail(Unknown, true)
	}
	sum := sha256.Sum256(raw)
	if !bytes.Equal(committed, []byte(hex.EncodeToString(sum[:]))) {
		return nil, false, fail(Unknown, true)
	}
	if d.check() != nil || ctx.Err() != nil {
		return nil, false, fail(Unknown, true)
	}
	return raw, true, nil
}

// exclusive creates name, private and new, and returns it open.
func (d *disk) exclusive(ctx context.Context, name string, mode int) (*os.File, error) {
	if ctx.Err() != nil || d.check() != nil {
		return nil, fail(Unknown, true)
	}
	fd, err := unix.Openat(d.dir, name, mode|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, fail(Unknown, true)
	}
	f := os.NewFile(uintptr(fd), name)
	meta, err := descriptor.Stat(fd)
	if err != nil || !descriptor.Private(meta, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) {
		f.Close()
		return nil, fail(Unknown, true)
	}
	return f, nil
}

// settle syncs the directory entry of a written and synced name and reads it
// back.
func (d *disk) settle(ctx context.Context, name string, raw []byte) error {
	if unix.Fsync(d.dir) != nil || d.check() != nil || ctx.Err() != nil {
		return fail(Unknown, true)
	}
	visible, present, e := d.readFile(name, len(raw))
	if e != nil || !present || !bytes.Equal(visible, raw) {
		return fail(Unknown, true)
	}
	return nil
}
func (d *disk) write(ctx context.Context, name string, raw []byte) error {
	f, err := d.exclusive(ctx, name, unix.O_WRONLY)
	if err != nil {
		return err
	}
	n, e := f.Write(raw)
	ok := e == nil && n == len(raw) && f.Sync() == nil
	closed := f.Close()
	if !ok || closed != nil {
		return fail(Unknown, true)
	}
	return d.settle(ctx, name, raw)
}

// attempt is a durable attempt without its commit. Its original descriptor
// stays open, so no replacement can take its identity.
type attempt struct {
	disk  *disk
	index int
	raw   []byte
	file  *os.File
	meta  unix.Stat_t
}

func (d *disk) prepare(ctx context.Context, index int, raw []byte) (staged, error) {
	if index < 1 || index > maxSteps || len(raw) > maxBytes {
		return nil, fail(Invalid, false)
	}
	name := stepName(index, "attempt")
	f, err := d.exclusive(ctx, name, unix.O_RDWR)
	if err != nil {
		return nil, err
	}
	a := &attempt{disk: d, index: index, raw: bytes.Clone(raw), file: f}
	n, e := f.Write(raw)
	ok := e == nil && n == len(raw) && f.Sync() == nil
	a.meta, err = descriptor.Stat(int(f.Fd()))
	if !ok || err != nil || d.settle(ctx, name, raw) != nil || a.verify(ctx) != nil {
		f.Close()
		return nil, fail(Unknown, true)
	}
	return a, nil
}

// verify requires the name to be still the held file, private and unchanged
// since it was synced, with exactly the prepared bytes; no commit; and no
// handoff artifact after this step.
func (a *attempt) verify(ctx context.Context) error {
	d := a.disk
	if a.file == nil || d.check() != nil || d.inventory(ctx, a.index+1) != nil {
		return fail(Unknown, true)
	}
	var named unix.Stat_t
	if err := unix.Fstatat(d.dir, stepName(a.index, "commit"), &named, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		return fail(Unknown, true)
	}
	held, err := descriptor.Stat(int(a.file.Fd()))
	if err != nil || !descriptor.Stable(held, a.meta) || !descriptor.Private(held, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) || unix.Fstatat(d.dir, stepName(a.index, "attempt"), &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(named, held) || held.Size != int64(len(a.raw)) {
		return fail(Unknown, true)
	}
	visible := make([]byte, len(a.raw))
	if _, err := a.file.ReadAt(visible, 0); err != nil || !bytes.Equal(visible, a.raw) {
		return fail(Unknown, true)
	}
	return nil
}
func (a *attempt) commit(ctx context.Context) error {
	sum := sha256.Sum256(a.raw)
	return a.disk.write(ctx, stepName(a.index, "commit"), []byte(hex.EncodeToString(sum[:])))
}
func (a *attempt) release() error {
	if a.file == nil {
		return nil
	}
	f := a.file
	a.file = nil
	return f.Close()
}

// poison is a one-shot best-effort additional durable fence. Partial attempt or
// commit files already block reopening. No failed operation is retried/cleaned.
func (d *disk) poison() error {
	if d.poisonAttempted {
		return d.poisonErr
	}
	d.poisonAttempted = true
	current, err := descriptor.Stat(d.dir)
	if err != nil || !descriptor.Same(current, d.dirMeta) || !qualified(current, d.roots.Chat.Identity) {
		d.poisonErr = fail(Unknown, true)
		return d.poisonErr
	}
	fd, err := unix.Openat(d.dir, unknownName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if errors.Is(err, unix.EEXIST) {
		return nil
	}
	if err != nil {
		d.poisonErr = fail(Unknown, true)
		return d.poisonErr
	}
	f := os.NewFile(uintptr(fd), unknownName)
	meta, e := descriptor.Stat(fd)
	if e != nil || !descriptor.Private(meta, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) {
		f.Close()
		d.poisonErr = fail(Unknown, true)
		return d.poisonErr
	}
	n, e := f.Write([]byte("UNKNOWN"))
	ok := e == nil && n == 7 && f.Sync() == nil
	closed := f.Close()
	if !ok || closed != nil || unix.Fsync(d.dir) != nil {
		d.poisonErr = fail(Unknown, true)
	}
	return d.poisonErr
}
func (d *disk) append(ctx context.Context, index int, raw []byte) (err error) {
	if index < 1 || index > maxSteps || len(raw) > maxBytes {
		return fail(Invalid, false)
	}
	if err = d.write(ctx, stepName(index, "attempt"), raw); err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	return d.write(ctx, stepName(index, "commit"), []byte(hex.EncodeToString(sum[:])))
}
func (d *disk) close() error {
	if d.closed {
		return d.closeErr
	}
	d.closed = true
	for _, fd := range []int{d.claim, d.dir, d.parent} {
		if fd >= 0 {
			d.closeErr = errors.Join(d.closeErr, unix.Close(fd))
		}
	}
	d.claim, d.dir, d.parent = -1, -1, -1
	return d.closeErr
}

// unresolved reports positive evidence of an unresolved publication in the
// held Chat directory: the unknown fence, or a step with only one of its files.
// It means nothing while another owner holds the claim and may be writing.
func (d *disk) unresolved() bool {
	if d.fenced() {
		return true
	}
	for index := 1; index <= maxSteps; index++ {
		if d.named(stepName(index, "attempt")) != d.named(stepName(index, "commit")) {
			return true
		}
	}
	return false
}

// fenced reports the durable unknown fence, which no owner ever removes.
func (d *disk) fenced() bool { return d.named(unknownName) }
func (d *disk) named(name string) bool {
	var meta unix.Stat_t
	return unix.Fstatat(d.dir, name, &meta, unix.AT_SYMLINK_NOFOLLOW) == nil
}

// each visits every name of the open directory, in batches and to its end. The
// total has no limit: Chat keeps unrelated files, and a limit that counts them
// fences a healthy store. A finished context stops it between batches.
func (d *disk) each(ctx context.Context, f *os.File, visit func(string) error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		names, err := d.batch(f, scanBatch)
		for _, name := range names {
			if err := visit(name); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// inventory refuses gaps, orphan commits, unexpected handoff artifacts, or a
// removed claim followed by retained evidence. Unrelated Chat files are not
// decoded, modified, counted or treated as retirement evidence.
func (d *disk) inventory(ctx context.Context, firstMissing int) error {
	fd, err := unix.Openat(d.dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fail(Unknown, true)
	}
	f := os.NewFile(uintptr(fd), "chat-handoff-directory")
	err = d.each(ctx, f, func(name string) error {
		if !strings.HasPrefix(name, "chat-handoff") || name == claimName {
			return nil
		}
		if name == unknownName {
			return fail(Unknown, true)
		}
		suffix := strings.TrimPrefix(name, "chat-handoff-")
		parts := strings.Split(suffix, ".")
		if len(parts) != 2 || (parts[1] != "attempt" && parts[1] != "commit") {
			return fail(Unknown, true)
		}
		index, err := strconv.Atoi(parts[0])
		if err != nil || index < 1 || index > maxSteps || name != stepName(index, parts[1]) || index >= firstMissing {
			return fail(Unknown, true)
		}
		return nil
	})
	closed := f.Close()
	if err != nil || closed != nil {
		return fail(Unknown, true)
	}
	return nil
}
