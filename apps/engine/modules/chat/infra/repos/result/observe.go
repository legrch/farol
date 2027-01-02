//go:build darwin || linux

package result

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/pkg/descriptor"
)

// No mutable owner, fsync, repair, fence publication or retirement path reaches
// this selected adapter. Its existing claim is opened read-only and released at
// the end of one query. A retained UNKNOWN marker remains an explicit observation.
type archiveDisk struct {
	d           *resultDisk
	claim       []byte
	unknown     bool
	unknownMeta unix.Stat_t
}

func openArchiveDisk(ctx context.Context, root Root) (_ *archiveDisk, err error) {
	if !opaque.Valid(root.ProfileID) || root.Identity.Device == 0 || root.Identity.Inode == 0 || root.Identity.OwnerUID != uint32(os.Geteuid()) || !filepath.IsAbs(root.Path) || filepath.Clean(root.Path) != root.Path {
		return nil, Invalid
	}
	canonical, err := filepath.EvalSymlinks(root.Path)
	if err != nil {
		return nil, missingRoot(root.Path, err)
	}
	if canonical != root.Path {
		return nil, Refused
	}
	d := &resultDisk{
		root:   root,
		rootFD: -1,
		dir:    -1,
		claim:  -1,
	}
	retained := false
	defer func() {
		if !retained && d.close() != nil {
			err = Unavailable
		}
	}()
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	d.rootFD, err = unix.Open(root.Path, flags, 0)
	if err != nil {
		return nil, openFailure(err)
	}
	d.rootMeta, err = descriptor.Stat(d.rootFD)
	if err != nil || !resultQualified(d.rootMeta, root.Identity) || d.checkRoots(false) != nil {
		return nil, Refused
	}
	d.dir, err = unix.Openat(d.rootFD, resultChild, flags, 0)
	if err != nil {
		return nil, openFailure(err)
	}
	d.dirMeta, err = descriptor.Stat(d.dir)
	if err != nil || !descriptor.Private(d.dirMeta, unix.S_IFDIR, 0700, root.Identity.OwnerUID) {
		return nil, Refused
	}
	d.childIdentity = journal.Root{
		Device:   uint64(d.dirMeta.Dev),
		Inode:    uint64(d.dirMeta.Ino),
		OwnerUID: d.dirMeta.Uid,
	}
	if !validRoots(root.Identity, d.childIdentity) || d.checkRoots(true) != nil {
		return nil, Refused
	}
	d.claim, err = unix.Openat(d.dir, resultClaim, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, openFailure(err)
	}
	d.claimMeta, err = descriptor.Stat(d.claim)
	if err != nil || !descriptor.Private(d.claimMeta, unix.S_IFREG, 0600, root.Identity.OwnerUID) {
		return nil, Refused
	}
	if err := unix.Flock(d.claim, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, Unavailable // another owner holds the claim: busy, not refused
		}
		return nil, Refused
	}
	if d.checkPhysical() != nil {
		return nil, Refused
	}
	expected, err := json.Marshal(resultClaimRecord{1, root.ProfileID, root.Identity, d.identity()})
	if err != nil {
		return nil, Invalid
	}
	raw, err := archiveFile(ctx, d, resultClaim, len(expected))
	if err != nil {
		return nil, observed(err)
	}
	if !bytes.Equal(raw, expected) {
		return nil, Refused
	}
	a := &archiveDisk{
		d:     d,
		claim: raw,
	}
	err = unix.Fstatat(d.dir, resultUnknown, &a.unknownMeta, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil {
		a.unknown = true
		if !descriptor.Private(a.unknownMeta, unix.S_IFREG, 0600, root.Identity.OwnerUID) {
			return nil, Refused
		}
	} else if !errors.Is(err, unix.ENOENT) {
		return nil, Refused
	}
	if err := a.verify(ctx); err != nil {
		return nil, observed(err)
	}
	retained = true
	return a, nil
}

func (a *archiveDisk) verify(ctx context.Context) error {
	d := a.d
	if ctx.Err() != nil {
		return Unavailable
	}
	if d.checkPhysical() != nil {
		return Refused // a changed qualified identity is not unavailable storage
	}
	root, re := descriptor.Stat(d.rootFD)
	dir, de := descriptor.Stat(d.dir)
	if re != nil || de != nil || !descriptor.Stable(root, d.rootMeta) || !descriptor.Stable(dir, d.dirMeta) {
		return Refused
	}
	raw, err := archiveFile(ctx, d, resultClaim, len(a.claim))
	if err != nil {
		return observed(err)
	}
	if !bytes.Equal(raw, a.claim) {
		return Refused
	}
	var unknown unix.Stat_t
	err = unix.Fstatat(d.dir, resultUnknown, &unknown, unix.AT_SYMLINK_NOFOLLOW)
	if a.unknown {
		if err != nil || !descriptor.Stable(unknown, a.unknownMeta) {
			return Refused
		}
	} else if !errors.Is(err, unix.ENOENT) {
		return Refused
	}
	return nil
}

// Same descriptor/name/owner/root qualification as normal result reads, selected
// independently and using physical checks only. A retained result UNKNOWN is
// never bypassed to open a writer or advertised as a known-success publication.
func archiveFile(ctx context.Context, d *resultDisk, name string, limit int) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, Unavailable
	}
	if d.checkPhysical() != nil {
		return nil, Refused // a changed qualified identity is not unavailable storage
	}
	fd, err := unix.Openat(d.dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, openFailure(err)
	}
	f := os.NewFile(uintptr(fd), "chat-archive-observation")
	before, err := descriptor.Stat(fd)
	var named unix.Stat_t
	if err != nil || !descriptor.Private(before, unix.S_IFREG, 0600, d.root.Identity.OwnerUID) || before.Size < 1 || before.Size > int64(limit) || unix.Fstatat(d.dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(named, before) {
		_ = f.Close()
		return nil, Refused
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		_ = f.Close()
		return nil, openFailure(err) // listed store failures are unavailable; others refuse
	}
	after, se := descriptor.Stat(fd)
	ok := err == nil && se == nil && len(raw) == int(before.Size) && descriptor.Stable(before, after) && unix.Fstatat(d.dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) == nil && descriptor.Stable(named, after)
	closed := f.Close()
	if !ok || closed != nil || d.checkPhysical() != nil {
		return nil, Refused
	}
	if ctx.Err() != nil {
		return nil, Unavailable // the budget ended mid-read; the bytes were not judged
	}
	return raw, nil
}

func (a *archiveDisk) record(ctx context.Context, key string) (*repoport.ArchivedReply, string, error) {
	raw, err := archiveFile(ctx, a.d, key+".attempt", journal.MaxResultRecordBytes)
	if err != nil {
		return nil, "", err
	}
	commit, err := archiveFile(ctx, a.d, key+".commit", 64)
	if err != nil {
		return nil, "", observed(err)
	}
	sum := sha256.Sum256(raw)
	if !bytes.Equal(commit, []byte(hex.EncodeToString(sum[:]))) {
		return nil, "", Refused
	}
	r, err := decodeResult(raw)
	if err != nil || r.Root != a.d.root.Identity || r.StorageRoot != a.d.identity() || r.Request.Binding.ProfileID != a.d.root.ProfileID || resultKey(r.Request) != key {
		return nil, "", Refused
	}
	q := r.Request
	if !utf8.Valid(q.Payload) {
		return nil, q.Binding.OwnerID, nil
	}
	return &repoport.ArchivedReply{
		Summary: repoport.ArchiveSummary{
			Key:               key,
			ProfileID:         q.Binding.ProfileID,
			OwnerID:           q.Binding.OwnerID,
			BackendGeneration: q.Binding.BackendGeneration,
			OperationID:       q.Binding.OperationID,
			ResultID:          q.Result.ID,
			ConversationID:    q.Conversation.ProviderConversationID,
			RecordedOutcome:   string(q.Result.Outcome),
			Bytes:             len(q.Payload),
			Digest:            sum,
		},
		Text: string(q.Payload),
	}, q.Binding.OwnerID, nil
}

// A visitor streams qualified metadata to the retired namespace projection.
// It never escapes the original read-only claim or exposes unverified text.
// The answer says whether the namespace holds anything it could not show.
func (a *Archive) observeArchive(ctx context.Context, ownerID string, visit func(repoport.ArchiveSummary) error) (unresolved bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, a.limit)
	defer cancel()
	disk, err := openArchiveDisk(ctx, a.root)
	if err != nil {
		return false, err
	}
	defer func() {
		if disk.d.close() != nil {
			unresolved = false
			err = Unavailable
		}
	}()
	fd, err := unix.Openat(disk.d.dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, openFailure(err)
	}
	f := os.NewFile(uintptr(fd), "chat-archive-directory")
	defer func() {
		if f.Close() != nil {
			unresolved = false
			err = Unavailable
		}
	}()
	opened, err := descriptor.Stat(fd)
	if err != nil || !descriptor.Stable(opened, disk.d.dirMeta) {
		return false, Refused
	}
	unresolved = disk.unknown
	claimSeen := false
	for {
		if ctx.Err() != nil {
			return false, Unavailable
		}
		entries, readErr := f.ReadDir(64)
		if readErr != nil && readErr != io.EOF {
			return false, openFailure(readErr)
		}
		for _, entry := range entries {
			name := entry.Name()
			if name == resultClaim {
				claimSeen = true
				continue
			}
			if name == resultUnknown {
				continue
			}
			key, kind, ok := strings.Cut(name, ".")
			if !ok || !digest.Valid(key) || kind != "commit" && kind != "attempt" {
				unresolved = true
				continue
			}
			if kind == "attempt" {
				var commit unix.Stat_t
				if unix.Fstatat(disk.d.dir, key+".commit", &commit, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Private(commit, unix.S_IFREG, 0600, a.root.Identity.OwnerUID) {
					unresolved = true
				}
				continue
			}
			reply, owner, err := disk.record(ctx, key)
			if err != nil {
				return false, err
			}
			if owner != ownerID {
				continue
			}
			if reply == nil {
				unresolved = true
				continue
			}
			if err := visit(reply.Summary); err != nil {
				return false, err
			}
		}
		if readErr == io.EOF {
			break
		}
	}
	if !claimSeen {
		return false, Refused
	}
	if err := disk.verify(ctx); err != nil {
		return false, observed(err)
	}
	return unresolved, nil
}

func (a *Archive) readArchive(ctx context.Context, selection repoport.ArchiveReadSelection) (result *repoport.ArchivedReply, err error) {
	ctx, cancel := context.WithTimeout(ctx, a.limit)
	defer cancel()
	disk, err := openArchiveDisk(ctx, a.root)
	if err != nil {
		return nil, err
	}
	defer func() {
		if disk.d.close() != nil {
			result = nil
			err = Unavailable
		}
	}()
	reply, owner, err := disk.record(ctx, selection.Key)
	if err != nil {
		return nil, observed(err)
	}
	if reply == nil || owner != selection.OwnerID || reply.Summary.Digest != selection.Digest {
		return nil, Refused
	}
	again, owner, err := disk.record(ctx, selection.Key)
	if err != nil {
		return nil, observed(err)
	}
	if again == nil || owner != selection.OwnerID || *again != *reply {
		return nil, Refused
	}
	if err := disk.verify(ctx); err != nil {
		return nil, observed(err)
	}
	return reply, nil
}

// observed keeps an unavailable observation (an ended budget or a store that
// could not be read) distinct from a refusal of the bytes that were judged.
// Durable reference: missing or busy storage is unavailable; invalid committed
// pairs refuse.
func observed(err error) error {
	if errors.Is(err, Unavailable) {
		return Unavailable
	}
	return Refused
}

// openFailure separates a store that could not be opened now (missing, busy,
// out of descriptors, interrupted, I/O) from a name that resolves to something
// other than the owned regular file, such as a symlink refused by O_NOFOLLOW.
func openFailure(err error) error {
	switch {
	case errors.Is(err, unix.ENOENT), errors.Is(err, unix.EIO), errors.Is(err, unix.EINTR), errors.Is(err, unix.EAGAIN),
		errors.Is(err, unix.EMFILE), errors.Is(err, unix.ENFILE), errors.Is(err, unix.ENOMEM), errors.Is(err, unix.EBUSY):
		return Unavailable
	}
	return Refused
}

// missingRoot is Unavailable only when the root genuinely does not exist below
// a canonical, symlink-free existing ancestor. A dangling or other symlink on
// the way is an unsafe name and refuses.
func missingRoot(path string, err error) error {
	if !errors.Is(err, unix.ENOENT) {
		return openFailure(err)
	}
	for p := path; ; p = filepath.Dir(p) {
		info, lerr := os.Lstat(p)
		if lerr == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return Refused
			}
			if canonical, cerr := filepath.EvalSymlinks(p); cerr != nil || canonical != p {
				return Refused
			}
			return Unavailable
		}
		if !errors.Is(lerr, unix.ENOENT) {
			return openFailure(lerr)
		}
		if p == filepath.Dir(p) {
			return Refused
		}
	}
}
