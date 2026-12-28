//go:build darwin || linux

package recovery

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// preserve is the durable preservation of the inspected empty Chat: one
// permanent pending intent, then the archive rename and a fresh private Chat,
// verified before it returns. Its descriptors close parent's parent first,
// then the parent.
func preserve(ctx context.Context, in domainrecovery.EmptyRecoveryInput, v domainrecovery.EmptyRecoveryInspection, rechecks store.RecoveryRechecks) (_ *Preservation, resultErr error) {
	if ctx == nil || ctx.Err() != nil || rechecks.Handoff == nil || rechecks.Lifecycle == nil || rechecks.Results == nil || v.Plan.Selection != in.Selection || rechecks.Handoff() != nil || rechecks.Lifecycle() != nil || rechecks.Results() != nil {
		return nil, handoff.Refused
	}
	fd, err := Parent(profile.Binding(in.Profile))
	if err != nil {
		return nil, err
	}
	defer func() {
		if unix.Close(fd) != nil {
			resultErr = handoff.Unknown
		}
	}()
	intentParent, err := unix.Openat(fd, "..", profile.OpenFlags, 0)
	if err != nil {
		return nil, handoff.Refused
	}
	defer func() {
		if unix.Close(intentParent) != nil {
			resultErr = handoff.Unknown
		}
	}()
	intentName := filepath.Base(in.Profile.Root) + Pending
	var absent unix.Stat_t
	if !errors.Is(unix.Fstatat(fd, v.Plan.ArchiveName, &absent, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT) || !errors.Is(unix.Fstatat(intentParent, intentName, &absent, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT) {
		return nil, handoff.Refused
	}
	files, err := ArchiveFiles(ctx, profile.Root(v.Chat))
	if err != nil {
		return nil, err
	}
	raw, err := EncodeIntent(in)
	if err != nil || len(raw) > 65536 {
		return nil, handoff.Invalid
	}
	// One permanent intent, before the first preservation/creation effect.
	// No retry, replacement, deletion, automatic rollback or UNKNOWN upgrade.
	f, err := unix.Openat(intentParent, intentName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, handoff.Unknown
	}
	file := os.NewFile(uintptr(f), Pending)
	n, writeErr := file.Write(raw)
	syncErr := file.Sync()
	var intent unix.Stat_t
	statErr := unix.Fstat(f, &intent)
	closeErr := file.Close()
	if n != len(raw) || writeErr != nil || syncErr != nil || statErr != nil || uint32(intent.Mode)&unix.S_IFMT != unix.S_IFREG || uint32(intent.Mode)&07777 != 0600 || intent.Uid != v.Chat.OwnerUID || intent.Nlink != 1 || intent.Size != int64(len(raw)) || closeErr != nil || unix.Fsync(intentParent) != nil || ctx.Err() != nil {
		return nil, fmt.Errorf("pending durability: %w", handoff.Unknown)
	}
	if err := rechecks.Handoff(); err != nil {
		return nil, fmt.Errorf("old handoff recheck: %w", errors.Join(handoff.Unknown, err))
	}
	if err := rechecks.Lifecycle(); err != nil {
		return nil, fmt.Errorf("old lifecycle recheck: %w", errors.Join(handoff.Unknown, err))
	}
	if err := rechecks.Results(); err != nil {
		return nil, fmt.Errorf("old results recheck: %w", errors.Join(handoff.Unknown, err))
	}
	current, err := ArchiveFiles(ctx, profile.Root(v.Chat))
	if err != nil || !reflect.DeepEqual(files, current) {
		return nil, fmt.Errorf("old inventory recheck: %w", errors.Join(handoff.Unknown, err))
	}
	if err := renameArchive(fd, "chat", v.Plan.ArchiveName); err != nil {
		return nil, fmt.Errorf("archive rename: %w", errors.Join(handoff.Unknown, err))
	}
	if unix.Fsync(fd) != nil {
		return nil, fmt.Errorf("archive durability: %w", handoff.Unknown)
	}
	archive := profile.Root(v.Chat)
	archive.Path = filepath.Join(in.Profile.Root, v.Plan.ArchiveName)
	if unix.Mkdirat(fd, "chat", 0700) != nil || unix.Fsync(fd) != nil {
		return nil, handoff.Unknown
	}
	var fresh unix.Stat_t
	if unix.Fstatat(fd, "chat", &fresh, unix.AT_SYMLINK_NOFOLLOW) != nil || uint32(fresh.Mode)&unix.S_IFMT != unix.S_IFDIR || uint32(fresh.Mode)&07777 != 0700 || fresh.Uid != v.Chat.OwnerUID || uint64(fresh.Dev) != v.Chat.Device || fresh.Ino == v.Chat.Inode {
		return nil, handoff.Unknown
	}
	p := &Preservation{Archive: archive, NewChat: profile.Root{Path: v.Chat.Path, ProfileID: v.Chat.ProfileID, Device: uint64(fresh.Dev), Inode: fresh.Ino, OwnerUID: fresh.Uid, Mode: 0700}, Files: files, PendingDigest: sha256.Sum256(raw), PendingIdentity: File{Device: uint64(intent.Dev), Inode: intent.Ino, Mode: uint32(intent.Mode), OwnerUID: intent.Uid, SHA256: sha256.Sum256(raw)}}
	if Verify(ctx, profile.Binding(in.Profile), profile.Root(v.Computer), profile.Root(v.Task), p) != nil {
		return nil, handoff.Unknown
	}
	return p, nil
}
