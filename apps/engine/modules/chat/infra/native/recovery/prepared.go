//go:build darwin || linux

package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	recoverydomain "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	"github.com/legrch/farol/pkg/limit"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// pending reads the prepared pending intent and requires it to be exactly the
// selected original input, unchanged across the read.
func pending(in store.PreparedEmptyInput) (value File, resultErr error) {
	before, err := PendingFile(in.Original.Profile.Root)
	if err != nil || before.SHA256 != in.PendingSHA {
		return value, handoff.Refused
	}
	path := PendingPath(in.Original.Profile.Root)
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return value, handoff.Refused
	}
	f := os.NewFile(uintptr(fd), "prepared-empty-intent-inspection")
	defer func() { resultErr = errors.Join(resultErr, f.Close()) }()
	var a, b, named unix.Stat_t
	if unix.Fstat(fd, &a) != nil || uint32(a.Mode)&unix.S_IFMT != unix.S_IFREG || uint32(a.Mode) != before.Mode || uint64(a.Dev) != before.Device || a.Ino != before.Inode || a.Uid != before.OwnerUID || a.Nlink != 1 || a.Size < 2 || a.Size > 65536 {
		return value, handoff.Refused
	}
	raw, err := limit.Read(f, 65536)
	if err != nil || int64(len(raw)) != a.Size || unix.Fstat(fd, &b) != nil || unix.Lstat(path, &named) != nil || !SameStat(a, b) || !SameStat(b, named) || !PendingMatches(raw, in) {
		return value, handoff.Refused
	}
	after, err := PendingFile(in.Original.Profile.Root)
	if err != nil || before != after {
		return value, handoff.Refused
	}
	return after, nil
}

// archived requires the original Chat archive to be the exact closed Chat it
// was, with its exact handoff chain and only its original results claim.
func archived(ctx context.Context, in store.PreparedEmptyInput, rules capability.HandoffRules) (map[string]File, error) {
	old := in.Original.Selection.Current.ChatRoot
	archive := profile.Root{Path: filepath.Join(in.Original.Profile.Root, "chat-retired-"+in.Original.Selection.OperationID), ProfileID: in.Original.Profile.ProfileID, Device: old.Device, Inode: old.Inode, OwnerUID: old.OwnerUID, Mode: 0700}
	if err := Directory(ctx, archive, kinds(recoverydomain.ChatNames(in.OriginalSteps))); err != nil {
		return nil, err
	}
	files, err := ArchiveFiles(ctx, archive)
	if err != nil {
		return nil, err
	}
	last := fmt.Sprintf("chat-handoff-%04d", in.OriginalSteps)
	selected := in.Original.Selection
	commit := hex.EncodeToString(selected.HeadDigest[:])
	if files[last+".attempt"].SHA256 != selected.HeadDigest || files[last+".commit"].SHA256 != sha256.Sum256([]byte(commit)) || files["chat-lifecycle.json"].SHA256 != selected.LifecycleDigest {
		return nil, handoff.Refused
	}
	records := make([]handoffrepo.ArchivedRecord, in.OriginalSteps)
	for index := 1; index <= in.OriginalSteps; index++ {
		name := fmt.Sprintf("chat-handoff-%04d", index)
		attempt, err := readArchived(filepath.Join(archive.Path, name+".attempt"), files[name+".attempt"])
		if err != nil {
			return nil, err
		}
		committed, err := readArchived(filepath.Join(archive.Path, name+".commit"), files[name+".commit"])
		if err != nil {
			return nil, err
		}
		records[index-1] = handoffrepo.ArchivedRecord{Attempt: attempt, Commit: string(committed)}
	}
	roots := handoffrepo.Roots{Rules: rules, ProfileID: in.Original.Profile.ProfileID, Parent: handoffrepo.Root{Path: in.Original.Profile.Root, Identity: selected.Current.ParentRoot}, Chat: handoffrepo.Root{Path: archive.Path, Identity: selected.Current.ChatRoot}}
	if err := handoffrepo.ValidateArchivedEmptyRecords(ctx, roots, selected.Current, selected.HeadDigest, records); err != nil {
		return nil, err
	}
	// The archive's results namespace must still contain only its original claim.
	resultDir, ok := files["chat-results"]
	if !ok {
		return nil, handoff.Refused
	}
	root := profile.Root{Path: filepath.Join(archive.Path, "chat-results"), Device: resultDir.Device, Inode: resultDir.Inode, OwnerUID: resultDir.OwnerUID, Mode: 0700}
	if err := Directory(ctx, root, map[string]uint32{"chat-results.claim": unix.S_IFREG}); err != nil {
		return nil, err
	}
	return files, nil
}

// readArchived reads one archived record and requires its exact identity and
// digest.
func readArchived(path string, expected File) (raw []byte, resultErr error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, handoff.Refused
	}
	f := os.NewFile(uintptr(fd), "prepared-empty-archive-record")
	defer func() { resultErr = errors.Join(resultErr, f.Close()) }()
	var a, b, n unix.Stat_t
	if unix.Fstat(fd, &a) != nil || uint32(a.Mode)&unix.S_IFMT != unix.S_IFREG || uint32(a.Mode) != expected.Mode || uint64(a.Dev) != expected.Device || a.Ino != expected.Inode || a.Uid != expected.OwnerUID || a.Nlink != 1 || a.Size < 1 || a.Size > 16384 {
		return nil, handoff.Refused
	}
	raw, err = limit.Read(f, 16384)
	if err != nil || int64(len(raw)) != a.Size || sha256.Sum256(raw) != expected.SHA256 || unix.Fstat(fd, &b) != nil || unix.Lstat(path, &n) != nil || !SameStat(a, b) || !SameStat(b, n) {
		return nil, handoff.Refused
	}
	return raw, nil
}
