//go:build darwin || linux

package codex

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"golang.org/x/sys/unix"
)

func gitMetadataLine(data []byte) (string, error) {
	line := strings.TrimSuffix(string(data), "\n")
	if line == "" || strings.TrimSpace(line) != line || strings.ContainsAny(line, "\x00\r\n\t\\") {
		return "", domain.ErrIdentity
	}
	return line, nil
}

func gitMetadataTarget(base, line string) (string, error) {
	if line == "" || len(line) > gitMetadataMaxBytes || strings.TrimSpace(line) != line {
		return "", domain.ErrIdentity
	}
	target := line
	// Only leading parent traversals are supported. Cleaning an arbitrary
	// component/.. could otherwise erase a symlink that Git would traverse.
	if filepath.IsAbs(line) {
		if filepath.Clean(line) != line {
			return "", domain.ErrIdentity
		}
	} else {
		parts := strings.Split(line, "/")
		leading := true
		for _, part := range parts {
			if part == ".." && leading {
				continue
			}
			leading = false
			if part == "" || part == "." || part == ".." {
				return "", domain.ErrIdentity
			}
		}
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(base, target)
	}
	target = filepath.Clean(target)
	if !canonical(target) {
		return "", domain.ErrIdentity
	}
	return target, nil
}

func (r *gitMetadataReader) pointer(path string) (string, error) {
	data, err := r.read(path)
	if err != nil {
		return "", err
	}
	line, err := gitMetadataLine(data)
	if err != nil {
		return "", err
	}
	return gitMetadataTarget(filepath.Dir(path), line)
}

// Validate the HEAD marker, without resolving a ref or reading a commit. Unborn
// repositories are supported. Other Git layouts/formats remain unsupported.
func (r *gitMetadataReader) head(directory string) error {
	data, err := r.read(filepath.Join(directory, "HEAD"))
	if err != nil {
		return err
	}
	line, err := gitMetadataLine(data)
	if err != nil {
		return err
	}
	if strings.HasPrefix(line, "ref: refs/") {
		if !gitRefName(strings.TrimPrefix(line, "ref: ")) {
			return domain.ErrIdentity
		}
		return nil
	}
	if !gitObjectID(line) {
		return domain.ErrIdentity
	}
	return nil
}

// gitRefName admits the names a ref is followed by. Git allows more characters;
// a ref outside these is not followed.
func gitRefName(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, ".lock") || strings.Contains(part, "..") {
			return false
		}
		for _, c := range part {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._-", c)) {
				return false
			}
		}
	}
	return true
}

// gitObjectID is a whole SHA-1 or SHA-256 name in lowercase hexadecimal.
func gitObjectID(line string) bool {
	if len(line) != 40 && len(line) != 64 {
		return false
	}
	for _, c := range line {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (r *gitMetadataReader) resolve(root task.Root) (string, error) {
	if err := r.check(); err != nil {
		return "", err
	}
	if !canonical(root.Path) || !canonical(root.GitCommonDirectory) {
		return "", domain.ErrIdentity
	}
	worktree, err := r.directory(root.Path)
	if err != nil {
		return "", err
	}
	if strconv.FormatUint(worktree.stamp.device, 10) != root.Device || strconv.FormatUint(worktree.stamp.inode, 10) != root.Inode {
		return "", domain.ErrIdentity
	}
	dot := filepath.Join(root.Path, ".git")
	var s unix.Stat_t
	if unix.Fstatat(int(worktree.file.Fd()), ".git", &s, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return "", domain.ErrIdentity
	}
	common := root.GitCommonDirectory
	r.gitDirectory = common
	switch s.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		if dot != common {
			return "", domain.ErrIdentity
		}
	case unix.S_IFREG:
		data, err := r.read(dot)
		if err != nil {
			return "", err
		}
		line, err := gitMetadataLine(data)
		if err != nil || !strings.HasPrefix(line, "gitdir: ") {
			return "", domain.ErrIdentity
		}
		admin, err := gitMetadataTarget(root.Path, strings.TrimPrefix(line, "gitdir: "))
		if err != nil || filepath.Dir(admin) != filepath.Join(common, "worktrees") {
			return "", domain.ErrIdentity
		}
		resolved, err := r.pointer(filepath.Join(admin, "commondir"))
		if err != nil {
			return "", err
		}
		if resolved != common {
			return "", domain.ErrIdentity
		}
		backlink, err := r.pointer(filepath.Join(admin, "gitdir"))
		if err != nil {
			return "", err
		}
		if backlink != dot {
			return "", domain.ErrIdentity
		}
		if err := r.head(admin); err != nil {
			return "", err
		}
		r.gitDirectory = admin
	default:
		return "", domain.ErrIdentity
	}
	for _, directory := range []string{common, filepath.Join(common, "objects"), filepath.Join(common, "refs")} {
		if _, err := r.directory(directory); err != nil {
			return "", err
		}
	}
	// A common directory redirect would change Git's own common-dir answer.
	// This supported topology ends at the explicitly selected common directory.
	parent := r.dirs[common]
	var redirect unix.Stat_t
	if err := unix.Fstatat(int(parent.file.Fd()), "commondir", &redirect, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		return "", domain.ErrIdentity
	}
	r.absent = append(r.absent, gitMetadataAbsent{parent, "commondir"})
	if err := r.head(common); err != nil {
		return "", err
	}
	return common, nil
}

func gitCommon(ctx context.Context, root task.Root) (string, error) {
	r := newGitMetadataReader(ctx)
	defer r.close()
	common, err := r.resolve(root)
	if err != nil {
		return "", err
	}
	if err := r.verify(); err != nil {
		return "", err
	}
	return common, nil
}
