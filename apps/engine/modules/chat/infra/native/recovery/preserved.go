//go:build darwin || linux

package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	recoverydomain "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/limit"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// preservedInventory is the captured inventory of a preserved profile. Prior
// archives remain opaque historical custody; their bytes never qualify current
// effects or authority. All names and contents are bounded; a hidden parent
// entry is not ignored merely because the three current journal roots
// validate.
type preservedInventory struct {
	root        profile.Root
	version     unix.Stat_t
	names       map[string]uint32
	metadata    *preservedMetadata
	archives    map[string]*preservedChat
	chat        *preservedChat
	archiveName string
}

type preservedMetadata struct {
	version unix.Stat_t
	digest  [32]byte
}

type preservedChat struct {
	root     profile.Root
	version  unix.Stat_t
	files    map[string]File
	versions map[string]unix.Stat_t
}

func preservedMetadataAt(ctx context.Context, path string) (value preservedMetadata, resultErr error) {
	if ctx == nil || ctx.Err() != nil {
		return value, handoff.Refused
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return value, handoff.Refused
	}
	f := os.NewFile(uintptr(fd), "preserved-profile-metadata")
	defer func() {
		if f.Close() != nil {
			resultErr = handoff.Refused
		}
	}()
	var before, after, named unix.Stat_t
	if unix.Fstat(fd, &before) != nil || uint32(before.Mode)&unix.S_IFMT != unix.S_IFREG || uint32(before.Mode)&07777 != 0600 || before.Uid != uint32(os.Geteuid()) || before.Nlink != 1 || before.Size < 1 || before.Size > 65536 || ctx.Err() != nil {
		return value, handoff.Refused
	}
	raw, err := limit.Read(f, 65536)
	if err != nil || len(raw) != int(before.Size) || unix.Fstat(fd, &after) != nil || unix.Lstat(path, &named) != nil || !SameStat(before, after) || !SameStat(after, named) || ctx.Err() != nil {
		return value, handoff.Refused
	}
	return preservedMetadata{version: before, digest: sha256.Sum256(raw)}, nil
}

func capturePreservedChat(ctx context.Context, root profile.Root) (*preservedChat, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, handoff.Refused
	}
	value := &preservedChat{root: root, versions: map[string]unix.Stat_t{}}
	if unix.Lstat(root.Path, &value.version) != nil {
		return nil, handoff.Refused
	}
	var err error
	value.files, err = ArchiveFiles(ctx, root)
	if err != nil {
		return nil, err
	}
	for name := range value.files {
		if ctx.Err() != nil {
			return nil, handoff.Refused
		}
		var version unix.Stat_t
		if unix.Lstat(filepath.Join(root.Path, name), &version) != nil {
			return nil, handoff.Refused
		}
		value.versions[name] = version
	}
	if err := verifyPreservedChat(ctx, value, root, false); err != nil {
		return nil, err
	}
	return value, nil
}

func verifyPreservedChat(ctx context.Context, original *preservedChat, root profile.Root, relocated bool) error {
	if ctx == nil || ctx.Err() != nil || original == nil {
		return handoff.Refused
	}
	var version unix.Stat_t
	if unix.Lstat(root.Path, &version) != nil {
		return handoff.Refused
	}
	before := original.version
	if relocated {
		// Only the known exclusive root rename may change this directory's times.
		// Every descendant keeps its complete original physical version and bytes.
		if before.Dev != version.Dev || before.Ino != version.Ino || before.Mode != version.Mode || before.Uid != version.Uid || before.Gid != version.Gid || before.Nlink != version.Nlink || before.Size != version.Size {
			return handoff.Refused
		}
	} else if !SameStat(before, version) {
		return handoff.Refused
	}
	current, err := ArchiveFiles(ctx, root)
	if err != nil || !reflect.DeepEqual(original.files, current) {
		return handoff.Refused
	}
	for name, before := range original.versions {
		var current unix.Stat_t
		if ctx.Err() != nil || unix.Lstat(filepath.Join(root.Path, name), &current) != nil || !SameStat(before, current) {
			return handoff.Refused
		}
	}
	var after unix.Stat_t
	if unix.Lstat(root.Path, &after) != nil || !SameStat(version, after) || ctx.Err() != nil {
		return handoff.Refused
	}
	return nil
}

// capturePreserved captures the profile root's entries: the three roots, an
// optional profile.json, at most eight prior archives, and the Chat. The
// archive this operation would create must not exist.
func capturePreserved(ctx context.Context, p profile.Binding, operationID string, chat profile.Root) (*preservedInventory, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, handoff.Refused
	}
	value := &preservedInventory{root: profile.Root{Path: p.Root, ProfileID: p.ProfileID, Device: p.Device, Inode: p.Inode, OwnerUID: chat.OwnerUID, Mode: 0700}, names: map[string]uint32{"computer": unix.S_IFDIR, "chat": unix.S_IFDIR, "task": unix.S_IFDIR}, archives: map[string]*preservedChat{}, archiveName: "chat-retired-" + operationID}
	if unix.Lstat(p.Root, &value.version) != nil {
		return nil, handoff.Refused
	}
	fd, err := unix.Open(p.Root, profile.OpenFlags, 0)
	if err != nil {
		return nil, handoff.Refused
	}
	f := os.NewFile(uintptr(fd), "preserved-profile-inventory")
	names, readErr := f.Readdirnames(13)
	more, endErr := f.Readdirnames(1)
	closeErr := f.Close()
	if readErr != nil && readErr != io.EOF || len(names) > 12 || len(more) != 0 || endErr != io.EOF || closeErr != nil || ctx.Err() != nil {
		return nil, handoff.Refused
	}
	for _, name := range names {
		if name == "computer" || name == "chat" || name == "task" {
			continue
		}
		if name == "profile.json" {
			metadata, err := preservedMetadataAt(ctx, filepath.Join(p.Root, name))
			if err != nil {
				return nil, err
			}
			value.metadata = &metadata
			value.names[name] = unix.S_IFREG
			continue
		}
		if !recoverydomain.PreservedArchive(name) || name == value.archiveName || len(value.archives) >= 8 {
			return nil, handoff.Refused
		}
		var st unix.Stat_t
		path := filepath.Join(p.Root, name)
		if unix.Lstat(path, &st) != nil || uint32(st.Mode)&unix.S_IFMT != unix.S_IFDIR || uint32(st.Mode)&07777 != 0700 || st.Uid != chat.OwnerUID || uint64(st.Dev) != chat.Device {
			return nil, handoff.Refused
		}
		archive, err := capturePreservedChat(ctx, profile.Root{Path: path, ProfileID: p.ProfileID, Device: uint64(st.Dev), Inode: st.Ino, OwnerUID: st.Uid, Mode: 0700})
		if err != nil {
			return nil, err
		}
		value.archives[name] = archive
		value.names[name] = unix.S_IFDIR
	}
	value.chat, err = capturePreservedChat(ctx, chat)
	if err != nil {
		return nil, err
	}
	if err := value.Verify(ctx, nil); err != nil {
		return nil, err
	}
	return value, nil
}

// Verify requires the captured inventory unchanged. After a preservation the
// profile root holds the new archive in addition and the original Chat is
// verified at the archive; only the known exclusive rename may change the
// relocated directory's times.
func (original *preservedInventory) Verify(ctx context.Context, preserved *store.RecoveryPreservation) error {
	if ctx == nil || ctx.Err() != nil || original == nil {
		return handoff.Refused
	}
	expected := make(map[string]uint32, len(original.names)+1)
	for name, kind := range original.names {
		expected[name] = kind
	}
	if preserved != nil {
		if filepath.Dir(preserved.Archive.Path) != original.root.Path || filepath.Base(preserved.Archive.Path) != original.archiveName {
			return handoff.Refused
		}
		expected[original.archiveName] = unix.S_IFDIR
	}
	if err := Directory(ctx, original.root, expected); err != nil {
		return err
	}
	var version unix.Stat_t
	if unix.Lstat(original.root.Path, &version) != nil {
		return handoff.Refused
	}
	before := original.version
	if preserved == nil {
		if !SameStat(before, version) {
			return handoff.Refused
		}
	} else if before.Dev != version.Dev || before.Ino != version.Ino || before.Mode != version.Mode || before.Uid != version.Uid || before.Gid != version.Gid || version.Nlink != before.Nlink+1 {
		return handoff.Refused
	}
	if original.metadata != nil {
		current, err := preservedMetadataAt(ctx, filepath.Join(original.root.Path, "profile.json"))
		if err != nil || current.digest != original.metadata.digest || !SameStat(original.metadata.version, current.version) {
			return handoff.Refused
		}
	}
	for _, archive := range original.archives {
		if err := verifyPreservedChat(ctx, archive, archive.root, false); err != nil {
			return err
		}
	}
	root := original.chat.root
	if preserved != nil {
		root = profile.Root(preserved.Archive)
	}
	if err := verifyPreservedChat(ctx, original.chat, root, preserved != nil); err != nil {
		return err
	}
	var after unix.Stat_t
	if unix.Lstat(original.root.Path, &after) != nil || !SameStat(version, after) || ctx.Err() != nil {
		return handoff.Refused
	}
	return nil
}

// preservedNamespaces is the exact native inventory of the three roots. An
// initial empty handoff chain has zero stage pairs; nonempty canonical stages
// have exactly their numbered attempt/commit pairs. The Computer root may also
// hold, by name, what ComputerExtra admits, as ComputerPaired accepts it. No
// other name is excused.
func preservedNamespaces(ctx context.Context, computer, chat, task profile.Root, steps int) error {
	if ctx == nil || ctx.Err() != nil || !recoverydomain.PreservedSteps(steps) {
		return profile.Fail(profile.Refused)
	}
	if err := Directory(ctx, task, map[string]uint32{}); err != nil {
		return err
	}
	if err := computerDirectory(ctx, computer); err != nil {
		return err
	}
	return Directory(ctx, chat, kinds(recoverydomain.ChatNames(steps)))
}

// preserveNonempty archives the inspected nonempty Chat. Canonical nonempty
// and UNKNOWN data is already qualified by the retained composite claims. It
// reuses the original bounded physical archive inventory and permanent intent
// name; both maintenance paths exclude each other and any unknown attempt. It
// runs only under trusted closed-host maintenance, never as an RPC.
func preserveNonempty(ctx context.Context, in recoverydomain.PreservedRecoveryInput, v recoverydomain.PreservedRecoveryInspection, rechecks store.PreservedRechecks) (_ *Preservation, resultErr error) {
	if ctx == nil || ctx.Err() != nil || rechecks.Handoff == nil || rechecks.Lifecycle == nil || rechecks.Results == nil || rechecks.Original == nil || rechecks.Started == nil || v.Plan.Selection != in.Selection || rechecks.Handoff() != nil || rechecks.Lifecycle() != nil || rechecks.Results() != nil {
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
	chat := profile.Root(v.Chat)
	files, err := ArchiveFiles(ctx, chat)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(in)
	if err != nil || len(raw) > 65536 {
		return nil, handoff.Invalid
	}
	// One permanent intent, before the first preservation/creation effect.
	// This is a new maintenance operation; no old ACK/retirement is minted.
	// No retry, replacement, deletion, automatic rollback or UNKNOWN upgrade.
	if ctx.Err() != nil {
		return nil, handoff.Refused
	}
	rechecks.Started()
	f, err := unix.Openat(intentParent, intentName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, handoff.Unknown
	}
	file := os.NewFile(uintptr(f), Pending)
	if ctx.Err() != nil {
		return nil, errors.Join(handoff.Unknown, file.Close())
	}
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
	current, err := ArchiveFiles(ctx, chat)
	if err != nil || ctx.Err() != nil || rechecks.Original() != nil || !reflect.DeepEqual(files, current) {
		return nil, fmt.Errorf("old inventory recheck: %w", errors.Join(handoff.Unknown, err))
	}
	if err := renameArchive(fd, "chat", v.Plan.ArchiveName); err != nil {
		return nil, fmt.Errorf("archive rename: %w", errors.Join(handoff.Unknown, err))
	}
	if unix.Fsync(fd) != nil || ctx.Err() != nil {
		return nil, fmt.Errorf("archive durability: %w", handoff.Unknown)
	}
	archive := chat
	archive.Path = filepath.Join(in.Profile.Root, v.Plan.ArchiveName)
	if ctx.Err() != nil || unix.Mkdirat(fd, "chat", 0700) != nil || unix.Fsync(fd) != nil || ctx.Err() != nil {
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
