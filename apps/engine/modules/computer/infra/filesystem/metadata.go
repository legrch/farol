package filesystem

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// `.git`, `commondir` and `gitdir` each hold one path line.
const maxMetadataBytes = 4 * 1024

// One discovery. The hooks are package-private fault points.
type metadataSearch struct {
	uid       uint32
	opening   func()            // before the root is opened
	listed    func(name string) // between a metadata file's lstat and its open
	found     func()            // between the two searches
	confirmed func()            // before the last look at the root
	seen      []witness         // what the current search stood on
}

// witness is one object a search stood on: its identity and, of a file whose
// text was read, its size and times. A directory's times move with unrelated
// entries and are not part of it.
type witness struct {
	device, inode     uint64
	size              int64
	modified, changed unix.Timespec
}

// GitMetadata reads where Git keeps the repository of the measured root. It
// reads files only, never runs Git and never follows a link.
//
// No result and no error means that there is nothing to approve: no `.git`
// entry, or a primary checkout whose full Git history the owner has not
// approved. A layout that is not followed is a refusal and grants nothing
// either. WORKSPACE_ROOT_CHANGED alone says that the path no longer names the
// measured folder, so that no evidence about it may be published.
//
// The `.git` pointer, `commondir` and the backlink of a linked worktree prove a
// relationship, not a permission: the result is what the owner is asked to
// approve, not a grant in itself.
//
// Everything is read twice. Unless both searches give the same answer on the
// same objects, something was changed while it was read, and there is no result.
func GitMetadata(ctx context.Context, measured port.Root, historyApproved bool) (*authority.GitMetadata, error) {
	return (&metadataSearch{uid: uint32(os.Getuid())}).discover(ctx, measured, historyApproved)
}

// GitMetadata reads Git the same way under either file policy.
func (w *Workspace) GitMetadata(ctx context.Context, measured port.Root, historyApproved bool) (*authority.GitMetadata, error) {
	return GitMetadata(ctx, measured, historyApproved)
}

// GitMetadata reads Git the same way under either file policy.
func (o *Policies) GitMetadata(ctx context.Context, measured port.Root, historyApproved bool) (*authority.GitMetadata, error) {
	return GitMetadata(ctx, measured, historyApproved)
}

func (s *metadataSearch) discover(ctx context.Context, measured port.Root, historyApproved bool) (*authority.GitMetadata, error) {
	if ctx == nil || !measuredRoot(measured) {
		return nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	if err := cancelled(ctx); err != nil {
		return nil, err
	}
	first, firstErr := s.search(ctx, measured, historyApproved)
	stood := s.seen
	if s.found != nil {
		s.found()
	}
	result, searchErr := s.search(ctx, measured, historyApproved)
	if s.confirmed != nil {
		s.confirmed()
	}
	// What was read, a refusal included, is reported only while the path still
	// names the measured folder.
	current, err := ObserveRoot(ctx, measured)
	if stopped := cancelled(ctx); stopped != nil {
		return nil, stopped
	}
	if err != nil || current != measured {
		return nil, refusal("WORKSPACE_ROOT_CHANGED")
	}
	if !slices.Equal(stood, s.seen) || !sameAnswer(first, firstErr, result, searchErr) {
		return nil, refusal("WORKSPACE_RACE_DETECTED")
	}
	return result, searchErr
}

// sameAnswer compares two searches' results and refusals by value.
func sameAnswer(a *authority.GitMetadata, aErr error, b *authority.GitMetadata, bErr error) bool {
	if (a == nil) != (b == nil) || a != nil && *a != *b {
		return false
	}
	var x, y *authority.Failure
	if errors.As(aErr, &x) != errors.As(bErr, &y) {
		return false
	}
	return x == nil || *x == *y
}

func (s *metadataSearch) search(ctx context.Context, measured port.Root, historyApproved bool) (*authority.GitMetadata, error) {
	s.seen = nil
	if s.opening != nil {
		s.opening()
	}
	root, info, err := spelledDirectory(ctx, measured.Path)
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	// The reads below hang off this descriptor, so a tree that stood at the path
	// only for the search is told apart from the measured one here.
	if strconv.FormatUint(uint64(info.Dev), 10) != measured.Device || strconv.FormatUint(info.Ino, 10) != measured.Inode {
		return nil, refusal("WORKSPACE_ROOT_CHANGED")
	}
	if !s.private(info) {
		return nil, pathRefusal("root", "unsafe_root")
	}
	s.stoodOn(info)
	var entry unix.Stat_t
	if err := unix.Fstatat(root, ".git", &entry, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil, nil
		}
		return nil, openAtError(err, "target")
	}
	dot := filepath.Join(measured.Path, ".git")
	if entry.Mode&unix.S_IFMT != unix.S_IFDIR {
		return s.linked(ctx, root, measured.Path, dot)
	}
	primary, err := directory(root, ".git")
	if err != nil {
		return nil, err
	}
	defer unix.Close(primary)
	opened, err := descriptor.Stat(primary)
	if err != nil || !s.private(opened) {
		return nil, refusal("WORKSPACE_PATH_REFUSED")
	}
	s.stoodOn(opened)
	// A disk that folds case also opens `.GIT`, which is not the path granted.
	if physical, err := (profile.Native{}).PhysicalPath(primary); err != nil || physical != dot {
		return nil, refusal("WORKSPACE_PATH_REFUSED")
	}
	if !historyApproved {
		return nil, nil
	}
	return &authority.GitMetadata{GitDirectory: dot, CommonDirectory: dot}, nil
}

// linked follows the `.git` file of a linked worktree. A submodule has such a
// file too, but no `commondir`, and is not followed.
func (s *metadataSearch) linked(ctx context.Context, root int, rootPath, dot string) (*authority.GitMetadata, error) {
	text, err := s.text(root, ".git")
	if err != nil {
		return nil, err
	}
	line, named := strings.CutPrefix(text, "gitdir: ")
	gitDirectory, ok := pointed(rootPath, line)
	if !named || !ok {
		return nil, refusal("WORKSPACE_PATH_REFUSED")
	}
	admin, err := s.directory(ctx, gitDirectory)
	if err != nil {
		return nil, err
	}
	defer unix.Close(admin)
	if text, err = s.text(admin, "commondir"); err != nil {
		return nil, err
	}
	commonDirectory, ok := pointed(gitDirectory, text)
	if !ok {
		return nil, refusal("WORKSPACE_PATH_REFUSED")
	}
	common, err := s.directory(ctx, commonDirectory)
	if err != nil {
		return nil, err
	}
	unix.Close(common)
	worktrees := filepath.Dir(gitDirectory)
	if filepath.Base(worktrees) != "worktrees" || filepath.Dir(worktrees) != commonDirectory {
		return nil, refusal("WORKSPACE_PATH_REFUSED")
	}
	if text, err = s.text(admin, "gitdir"); err != nil {
		return nil, err
	}
	if back, ok := pointed(gitDirectory, text); !ok || back != dot {
		return nil, refusal("WORKSPACE_PATH_REFUSED")
	}
	return &authority.GitMetadata{GitDirectory: gitDirectory, CommonDirectory: commonDirectory}, nil
}

// directory opens one metadata directory that only its owner can change.
func (s *metadataSearch) directory(ctx context.Context, path string) (int, error) {
	fd, info, err := spelledDirectory(ctx, path)
	if err != nil {
		return -1, err
	}
	if !s.private(info) {
		unix.Close(fd)
		return -1, refusal("WORKSPACE_PATH_REFUSED")
	}
	s.stoodOn(info)
	return fd, nil
}

func (s *metadataSearch) stoodOn(directory unix.Stat_t) {
	s.seen = append(s.seen, witness{device: uint64(directory.Dev), inode: uint64(directory.Ino)})
}

func (s *metadataSearch) private(info unix.Stat_t) bool {
	return info.Uid == s.uid && info.Mode&0o022 == 0
}

// text reads one small metadata file. A pipe is never waited for: the type is
// checked before the open, and the open does not block if it changed since.
func (s *metadataSearch) text(parent int, name string) (string, error) {
	var listed unix.Stat_t
	if err := unix.Fstatat(parent, name, &listed, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return "", refusal("WORKSPACE_PATH_REFUSED")
		}
		return "", openAtError(err, "target")
	}
	if listed.Mode&unix.S_IFMT == unix.S_IFLNK {
		return "", pathRefusal("target", "link_not_supported")
	}
	if listed.Mode&unix.S_IFMT != unix.S_IFREG {
		return "", refusal("WORKSPACE_NOT_A_FILE")
	}
	if s.listed != nil {
		s.listed(name)
	}
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", openAtError(err, "target")
	}
	defer unix.Close(fd)
	opened, err := descriptor.Stat(fd)
	if err != nil || !stable(listed, opened) {
		return "", refusal("WORKSPACE_RACE_DETECTED")
	}
	if !s.private(opened) {
		return "", refusal("WORKSPACE_PATH_REFUSED")
	}
	s.seen = append(s.seen, witness{
		device: uint64(opened.Dev), inode: uint64(opened.Ino), size: opened.Size,
		modified: opened.Mtim, changed: opened.Ctim,
	})
	raw := make([]byte, maxMetadataBytes+1)
	size := 0
	for size < len(raw) {
		n, err := unix.Pread(fd, raw[size:], int64(size))
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return "", refusal("WORKSPACE_RACE_DETECTED")
		}
		if n == 0 {
			break
		}
		size += n
	}
	if size > maxMetadataBytes {
		return "", refusal("WORKSPACE_FILE_TOO_LARGE")
	}
	if !utf8.Valid(raw[:size]) {
		return "", refusal("WORKSPACE_NOT_TEXT")
	}
	return strings.TrimPrefix(string(raw[:size]), "\ufeff"), nil
}

// spelledDirectory opens a directory by its absolute path, following no link in
// any component, and requires the path to be the one the disk holds. A disk that
// folds case would otherwise let one folder be approved, and later refused,
// under a path that is not its own.
func spelledDirectory(ctx context.Context, path string) (int, unix.Stat_t, error) {
	var info unix.Stat_t
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, info, openAtError(err, "root")
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if err := cancelled(ctx); err != nil {
			unix.Close(fd)
			return -1, info, err
		}
		child, err := directory(fd, part)
		unix.Close(fd)
		if err != nil {
			return -1, info, err
		}
		fd = child
	}
	if physical, err := (profile.Native{}).PhysicalPath(fd); err != nil || physical != path {
		unix.Close(fd)
		return -1, info, refusal("WORKSPACE_PATH_REFUSED")
	}
	if info, err = descriptor.Stat(fd); err != nil {
		unix.Close(fd)
		return -1, info, refusal("WORKSPACE_PATH_REFUSED")
	}
	return fd, info, nil
}

// pointed resolves the single path line of a metadata file against the
// directory that holds it.
func pointed(base, text string) (string, bool) {
	line := strings.TrimSuffix(text, "\n")
	if line == "" || strings.ContainsAny(line, "\x00\r\n") || strings.TrimFunc(line, scriptSpace) != line {
		return "", false
	}
	if !filepath.IsAbs(line) {
		line = filepath.Join(base, line)
	}
	target := filepath.Clean(line)
	return target, metadataPath(target)
}

// The blanks that the TypeScript owner of this rule trims: Go counts U+0085
// among them and not U+FEFF.
func scriptSpace(r rune) bool {
	return r == '\ufeff' || r != '\u0085' && unicode.IsSpace(r)
}

// A path that a metadata grant may name. The length is in UTF-16 units, as the
// grant is read by TypeScript.
func metadataPath(value string) bool {
	return filepath.IsAbs(value) && filepath.Clean(value) == value && value != "/" &&
		len(utf16.Encode([]rune(value))) <= maxMetadataBytes && !strings.ContainsAny(value, "\x00\n\r\"\\")
}

// The request names a root this package can open again, with a whole identity.
func measuredRoot(root port.Root) bool {
	if _, err := components(root.Path, true, false); err != nil || !metadataPath(root.Path) {
		return false
	}
	_, deviceErr := strconv.ParseUint(root.Device, 10, 64)
	_, inodeErr := strconv.ParseUint(root.Inode, 10, 64)
	return deviceErr == nil && inodeErr == nil
}
