package access

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"sync"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
)

const stateName = "computer-access.json"
const lockName = "computer-access.lock"

// The first snapshot until it takes the store's name. One name, so a create
// clears what an interrupted one left and nothing of it stays in the root.
const firstName = ".computer-access-first.tmp"

type disk struct {
	root          string
	dir, lock     int
	identity      unix.Stat_t
	lockIdentity  unix.Stat_t
	syncDirectory func(int) error
	syncSnapshot  func(int) error
	publishMark   func(dir int, temporary, name string) error
	cleanup       nativeCleanup
	cleanupErr    error
	closeErr      error
	closed        bool
}

// private binds the descriptor predicate to the effective uid read at each call.
func private(s unix.Stat_t, kind uint32, mode uint32) bool {
	return descriptor.Private(s, kind, mode, uint32(os.Geteuid()))
}
func openDisk(root string) (*disk, error) {
	return openDiskWithCleanup(root, nativeCleanup{})
}
func openDiskWithCleanup(root string, cleanup nativeCleanup) (*disk, error) {
	return openDiskWithin(context.Background(), root, cleanup)
}

// Await waits, as long as ctx waits for a predecessor, while another holds the
// lock of the store below root, and takes nothing. A start asks it before it
// holds a lock that a predecessor needs in order to end. It reports only a
// holder that stays: whatever else is wrong is for the opening to say.
func Await(ctx context.Context, root string) error {
	fd, err := unix.Open(filepath.Join(root, lockName), unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	err = descriptor.Flock(ctx, fd, unix.LOCK_EX)
	_ = unix.Close(fd)
	if descriptor.Held(err) {
		return constructorError(refuse(err), ConstructorCleanupNotAcquired)
	}
	return nil
}

// Claim retains an existing profile lifetime lock for trusted boot. Copies share
// ownership; closing any copy closes the claim exactly once.
type Claim struct{ state *claimState }
type claimState struct {
	mu   sync.Mutex
	disk *disk
}

// ClaimExisting takes an existing lock immediately, without creating profile state.
func ClaimExisting(ctx context.Context, root string) (*Claim, error) {
	if ctx == nil {
		return nil, refuse()
	}
	if err := ctx.Err(); err != nil {
		return nil, refuse(err)
	}
	d, err := openDiskMode(ctx, root, nativeCleanup{}, false)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, refuse(err, d.close())
	}
	return &Claim{state: &claimState{disk: d}}, nil
}

// Check verifies the held profile and its named lock still have their original identity.
func (c *Claim) Check() error {
	if c == nil || c.state == nil {
		return refuse()
	}
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	return c.state.disk.check()
}

// Duplicate returns a close-on-exec duplicate of the held lock description.
// The caller owns the returned file and must close it without unlocking it.
func (c *Claim) Duplicate() (*os.File, error) {
	if c == nil || c.state == nil {
		return nil, refuse()
	}
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	d := c.state.disk
	if d == nil {
		return nil, refuse()
	}
	if err := d.check(); err != nil {
		return nil, err
	}
	fd, err := unix.FcntlInt(uintptr(d.lock), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, refuse(err)
	}
	if err := d.check(); err != nil {
		return nil, refuse(err, unix.Close(fd))
	}
	return os.NewFile(uintptr(fd), lockName), nil
}

// Close releases the claim once, including when called through copies.
func (c *Claim) Close() error {
	if c == nil || c.state == nil {
		return refuse()
	}
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	return c.state.disk.close()
}

// openDiskWithin waits for the lock as long as ctx waits for a predecessor.
func openDiskWithin(ctx context.Context, root string, cleanup nativeCleanup) (*disk, error) {
	return openDiskMode(ctx, root, cleanup, true)
}

func openDiskMode(ctx context.Context, root string, cleanup nativeCleanup, create bool) (*disk, error) {
	if !absolute(root) {
		return nil, constructorError(unavailable(), ConstructorCleanupNotAcquired)
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil || canonical != root {
		return nil, constructorError(refuse(err), ConstructorCleanupNotAcquired)
	}
	dir, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, constructorError(refuse(err), ConstructorCleanupNotAcquired)
	}
	d := &disk{root: root, dir: dir, lock: -1, syncDirectory: unix.Fsync, syncSnapshot: unix.Fsync, publishMark: descriptor.RenameNew, cleanup: cleanup}
	fail := func(primary error) (*disk, error) {
		closed := d.close()
		status := ConstructorCleanupConfirmed
		if closed != nil {
			status = ConstructorCleanupUnknown
		}
		return nil, constructorError(errors.Join(primary, closed), status)
	}
	if d.identity, err = descriptor.Stat(dir); err != nil || !private(d.identity, unix.S_IFDIR, 0700) {
		return fail(refuse(err))
	}
	flags := unix.O_RDWR | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	if create {
		flags |= unix.O_CREAT
	}
	d.lock, err = unix.Openat(dir, lockName, flags, 0600)
	if err != nil {
		return fail(refuse(err))
	}
	if d.lockIdentity, err = descriptor.Stat(d.lock); err != nil || !private(d.lockIdentity, unix.S_IFREG, 0600) {
		return fail(refuse(err))
	}
	if create {
		err = descriptor.Flock(ctx, d.lock, unix.LOCK_EX)
	} else {
		err = unix.Flock(d.lock, unix.LOCK_EX|unix.LOCK_NB)
	}
	if err != nil {
		return fail(refuse(err))
	}
	if err = d.check(); err != nil {
		return fail(err)
	}
	return d, nil
}
func (d *disk) check() error {
	if d.closed || d.dir < 0 || d.lock < 0 || d.cleanupErr != nil {
		return refuse(d.cleanupErr, d.closeErr)
	}
	var named, lock unix.Stat_t
	current, err := descriptor.Stat(d.dir)
	if err != nil || !descriptor.Same(current, d.identity) || !private(current, unix.S_IFDIR, 0700) {
		return refuse(err)
	}
	if err = unix.Lstat(d.root, &named); err != nil || !descriptor.Same(named, d.identity) || !private(named, unix.S_IFDIR, 0700) {
		return refuse(err)
	}
	current, err = descriptor.Stat(d.lock)
	if err != nil || !descriptor.Same(current, d.lockIdentity) || !private(current, unix.S_IFREG, 0600) {
		return refuse(err)
	}
	if err = unix.Fstatat(d.dir, lockName, &lock, unix.AT_SYMLINK_NOFOLLOW); err != nil || !descriptor.Same(lock, d.lockIdentity) || !private(lock, unix.S_IFREG, 0600) {
		return refuse(err)
	}
	canonical, err := filepath.EvalSymlinks(d.root)
	if err != nil || canonical != d.root {
		return refuse(err)
	}
	return nil
}
func (d *disk) close() error {
	if d.closed {
		return d.closeErr
	}
	d.closed = true
	failures := d.cleanupErr
	// A close attempt consumes the original description, even when its receipt
	// fails. Never retry a saved integer that the OS may already have reused.
	for _, owned := range []*int{&d.lock, &d.dir} {
		fd := *owned
		*owned = -1
		if fd >= 0 {
			if err := d.cleanup.fd(fd); err != nil {
				failures = errors.Join(failures, &cleanupFailure{cause: err})
			}
		}
	}
	if failures != nil {
		d.closeErr = refuse(failures)
	}
	return d.closeErr
}
func (d *disk) read() (raw []byte, err error) {
	if err = d.check(); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(d.dir, stateName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, refuse(err)
	}
	f := os.NewFile(uintptr(fd), stateName)
	defer func() {
		if closed := d.closeFile(f); closed != nil {
			raw, err = nil, refuse(err, closed)
		}
	}()
	before, err := descriptor.Stat(fd)
	if err != nil || !private(before, unix.S_IFREG, 0600) || before.Size < 1 || before.Size > maxReadStateBytes {
		return nil, refuse(err)
	}
	raw, err = limit.Read(f, maxReadStateBytes)
	if err != nil {
		return nil, refuse(err)
	}
	after, err := descriptor.Stat(fd)
	var named unix.Stat_t
	// Reading may change atime; only authority-relevant metadata must remain stable.
	if err != nil || !descriptor.Stable(before, after) {
		return nil, refuse(err)
	}
	if err = unix.Fstatat(d.dir, stateName, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil || !descriptor.Stable(named, after) || !private(named, unix.S_IFREG, 0600) {
		return nil, refuse(err)
	}
	if err = d.check(); err != nil {
		return nil, err
	}
	return raw, nil
}
func digest(raw []byte) [32]byte { return sha256.Sum256(raw) }

// unserved refuses where something only a served profile leaves stands without
// its store: the lock's transition mark, or a journal or its witness. A store
// made there would overlay a former life with an empty one.
func (d *disk) unserved() error {
	if marked, err := d.journalMarked(); err != nil || marked {
		return refuse(unix.EEXIST, err)
	}
	for _, name := range []string{
		transitionName, stopLedgerName, stopWitnessName, connectionCheckName, connectionCheckWitnessName,
		historyCheckFile.name, historyCheckFile.witness,
	} {
		var info unix.Stat_t
		if err := unix.Fstatat(d.dir, name, &info, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
			return refuse(unix.EEXIST, err)
		}
	}
	return nil
}

// create publishes the first snapshot and never replaces a file. It is written
// and synced under a private name and only then given the store's, so that no
// part of a store is ever at that name: a start that was killed, or met a full
// disk, leaves at most that private file, and the next create goes through. A
// store that is that very snapshot is what this create would publish: a core
// that still ran when the desktop chose to create made it.
func (d *disk) create(raw []byte) error {
	if err := d.check(); err != nil {
		return err
	}
	// Alone under the held lock, so what is absent stays absent until the rename.
	var standing unix.Stat_t
	if err := unix.Fstatat(d.dir, stateName, &standing, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		if err != nil {
			return refuse(err)
		}
		held, err := d.read()
		if err != nil || !bytes.Equal(held, raw) {
			return refuse(unix.EEXIST, err)
		}
		return nil
	}
	if err := d.unserved(); err != nil {
		return err
	}
	if err := unix.Unlinkat(d.dir, firstName, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		return refuse(err)
	}
	fd, err := unix.Openat(d.dir, firstName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return refuse(err)
	}
	f := os.NewFile(uintptr(fd), firstName)
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, d.closeFile(f)); err == nil {
		err = descriptor.RenameNew(d.dir, firstName, stateName)
	}
	if err != nil {
		return refuse(err, unix.Unlinkat(d.dir, firstName, 0))
	}
	if err = d.syncDirectory(d.dir); err != nil {
		return &CommitFailure{Unknown: true, cause: err}
	}
	if err = d.check(); err != nil {
		return &CommitFailure{Unknown: true, cause: err}
	}
	return nil
}
func (d *disk) write(raw []byte, expected [32]byte) error {
	return d.writeWithPublication(raw, expected, nil)
}

// A current-consent refusal before rename is known and leaves Store usable for
// safe observation/retirement. This classification never covers an attempted
// publication or an error after it.
type publicationRefusal struct{ cause error }

func (e *publicationRefusal) Error() string { return unavailable().Error() }
func (e *publicationRefusal) Unwrap() error { return errors.Join(unavailable(), e.cause) }

// Kind is Refused to keep the wire status refused with COMPUTER_AUTHORITY_STORE_UNAVAILABLE; changing it to Unavailable is a separate error-migration decision.
func (e *publicationRefusal) Kind() kernel.Kind {
	if e == nil {
		return kernel.Unknown
	}
	return kernel.Refused
}

func (d *disk) writeWithPublication(raw []byte, expected [32]byte, withPublication func(func() error) error) (err error) {
	if err = d.check(); err != nil {
		return err
	}
	name, err := descriptor.Name(".computer-access-", 16, ".tmp")
	if err != nil {
		return refuse(err)
	}
	fd, err := unix.Openat(d.dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return refuse(err)
	}
	f := os.NewFile(uintptr(fd), name)
	attempted, renamed := false, false
	defer func() {
		if !renamed {
			if removed := unix.Unlinkat(d.dir, name, 0); removed != nil && !errors.Is(removed, unix.ENOENT) {
				if attempted {
					err = &CommitFailure{Unknown: true, cause: errors.Join(err, removed)}
				} else {
					err = refuse(err, removed)
				}
			}
		}
	}()
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	closed := d.closeFile(f)
	if err != nil || closed != nil {
		return refuse(err, closed)
	}
	if err = d.check(); err != nil {
		return err
	}
	current, err := d.read()
	if err != nil || digest(current) != expected {
		return refuse(err)
	}
	// Store is already locked. Acquire any current owner gates only at final
	// publication, in Store -> owner order; never acquire Store inside them.
	calls, publicationClosed := 0, false
	var publicationErr error
	publish := func() error {
		if publicationClosed {
			return unavailable()
		}
		calls++
		if calls != 1 {
			return unavailable()
		}
		attempted = true
		if renameErr := unix.Renameat(d.dir, name, d.dir, stateName); renameErr != nil {
			publicationErr = &CommitFailure{Unknown: true, cause: renameErr}
		} else {
			renamed = true
		}
		return publicationErr
	}
	if withPublication == nil {
		err = publish()
	} else {
		err = withPublication(publish)
	}
	publicationClosed = true
	if !attempted {
		return &publicationRefusal{cause: err}
	}
	// Once rename was attempted, a lost/malformed guard acknowledgement or any
	// durability/readback failure remains UNKNOWN, even with visible new bytes.
	if err != nil || calls != 1 || publicationErr != nil {
		return &CommitFailure{Unknown: true, cause: errors.Join(err, publicationErr)}
	}
	if err = d.syncDirectory(d.dir); err != nil {
		return &CommitFailure{Unknown: true, cause: err}
	}
	if err = d.check(); err != nil {
		return &CommitFailure{Unknown: true, cause: err}
	}
	current, err = d.read()
	if err != nil || digest(current) != digest(raw) {
		return &CommitFailure{Unknown: true, cause: err}
	}
	return nil
}

// confirm is a mandatory restore durability/reconciliation barrier. Observing
// a visible rename alone cannot enable authority after publication uncertainty.
// It never changes bytes, revision, participants or approval and never replays
// the original update/admission. The assembler receives no usable owner until
// both native syncs and the exact post-sync observation have succeeded.
func (d *disk) confirm(expected []byte) (err error) {
	if err = d.check(); err != nil {
		return err
	}
	fd, err := unix.Openat(d.dir, stateName, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return refuse(err)
	}
	file := os.NewFile(uintptr(fd), stateName)
	defer func() {
		if closed := d.closeFile(file); closed != nil {
			err = refuse(err, closed)
		}
	}()
	before, err := descriptor.Stat(fd)
	if err != nil || !private(before, unix.S_IFREG, 0600) || before.Size != int64(len(expected)) {
		return refuse(err)
	}
	raw, err := limit.Read(file, maxReadStateBytes)
	after, statErr := descriptor.Stat(fd)
	var named unix.Stat_t
	if err != nil || statErr != nil || !bytes.Equal(raw, expected) || !descriptor.Stable(before, after) {
		return refuse(err, statErr)
	}
	if err = unix.Fstatat(d.dir, stateName, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil || !descriptor.Stable(named, after) {
		return refuse(err)
	}
	if err = d.check(); err != nil {
		return err
	}
	if err = d.syncSnapshot(fd); err != nil {
		return &CommitFailure{Unknown: true, cause: err}
	}
	if err = d.syncDirectory(d.dir); err != nil {
		return &CommitFailure{Unknown: true, cause: err}
	}
	after, err = descriptor.Stat(fd)
	if err != nil || !descriptor.Stable(before, after) {
		return &CommitFailure{Unknown: true, cause: err}
	}
	if err = unix.Fstatat(d.dir, stateName, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil || !descriptor.Stable(named, after) {
		return &CommitFailure{Unknown: true, cause: err}
	}
	if err = d.check(); err != nil {
		return &CommitFailure{Unknown: true, cause: err}
	}
	current, err := d.read()
	if err != nil || !bytes.Equal(current, expected) {
		return &CommitFailure{Unknown: true, cause: err}
	}
	return nil
}
