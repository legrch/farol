//go:build darwin || linux

package codex

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"golang.org/x/sys/unix"
)

const (
	gitSymbolicRefs = 4       // HEAD among them: Git reads five refs in all
	gitPackedBytes  = 8 << 20 // some hundred thousand refs
)

var errReftable = fmt.Errorf("Git reftable ref storage: %w", domain.ErrUnavailable)

// Revisions reads the commit a folder is at from its Git metadata, through the
// reader the boundary uses. No Git runs, so no hook, setting or environment of
// the repository takes part. It reports what the ref names and reads no object.
// The answer holds for one moment: nothing keeps the folder there.
type Revisions struct{}

// Head names the commit of a worktree in lowercase hexadecimal. A ref that is
// missing, odd or kept in a reftable is unavailable and never guessed. One that
// moves under the read is read once more; a context that ended is not, and its
// error is kept beside the refusal.
//
// The length of a name is not checked against the repository's object format,
// which would mean reading its configuration. The answer is only shown, or
// compared with a revision a caller names: a corrupt ref equals no name that Git
// gave, and nothing is opened, run or stored by it.
func (Revisions) Head(ctx context.Context, root task.Root) (string, error) {
	for range 2 {
		id, err := gitHead(ctx, root)
		if err == nil {
			return id, nil
		}
		if errors.Is(err, errReftable) {
			return "", errReftable
		}
		if ended := ctx.Err(); ended != nil {
			return "", fmt.Errorf("%w: %w", domain.ErrUnavailable, ended)
		}
	}
	return "", domain.ErrUnavailable
}

// gitHead is one read of HEAD to the commit it names. It answers only when every
// file it read, and every ref it found absent, is still so at the end.
func gitHead(ctx context.Context, root task.Root) (string, error) {
	r := newGitMetadataReader(ctx)
	defer r.close()
	if err := r.loose(root.GitCommonDirectory); err != nil {
		return "", err
	}
	common, err := r.resolve(root)
	if err != nil {
		return "", err
	}
	line, err := r.line(filepath.Join(r.gitDirectory, "HEAD"))
	for followed := 0; err == nil; followed++ {
		name, symbolic := strings.CutPrefix(line, "ref: ")
		if !symbolic {
			break
		}
		if followed == gitSymbolicRefs {
			return "", domain.ErrIdentity
		}
		line, err = r.ref(common, name)
	}
	if err != nil {
		return "", err
	}
	if !gitObjectID(line) {
		return "", domain.ErrIdentity
	}
	if err := r.verify(); err != nil {
		return "", err
	}
	return line, nil
}

// loose refuses a repository that keeps its refs in tables, whose other ref
// files say nothing about where a ref is.
func (r *gitMetadataReader) loose(common string) error {
	directory, err := r.directory(common)
	if err != nil {
		return err
	}
	found, err := r.entry(directory, "reftable")
	if err != nil {
		return err
	}
	if found != 0 {
		return errReftable
	}
	return nil
}

// entry is the file type of name in directory, zero when there is none. An
// absence is recorded, so that the last check sees a file that appeared since.
func (r *gitMetadataReader) entry(directory *gitMetadataHeld, name string) (uint32, error) {
	var s unix.Stat_t
	err := unix.Fstatat(int(directory.file.Fd()), name, &s, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		r.absent = append(r.absent, gitMetadataAbsent{directory, name})
		return 0, nil
	}
	if err != nil {
		return 0, domain.ErrIdentity
	}
	return uint32(s.Mode) & unix.S_IFMT, nil
}

func (r *gitMetadataReader) line(path string) (string, error) {
	data, err := r.read(path)
	if err != nil {
		return "", err
	}
	return gitMetadataLine(data)
}

// ref is what one ref holds: its own file, or else its packed entry.
func (r *gitMetadataReader) ref(common, name string) (string, error) {
	if !strings.HasPrefix(name, "refs/") || !gitRefName(name) {
		return "", domain.ErrIdentity
	}
	// Git keeps these for each worktree and never packs them.
	own := slices.ContainsFunc([]string{"refs/bisect/", "refs/worktree/", "refs/rewritten/"},
		func(prefix string) bool { return strings.HasPrefix(name, prefix) })
	path := common
	if own {
		path = r.gitDirectory
	}
	parts := strings.Split(name, "/")
	for n, part := range parts {
		directory, err := r.directory(path)
		if err != nil {
			return "", err
		}
		kind, err := r.entry(directory, part)
		if err != nil {
			return "", err
		}
		path = filepath.Join(path, part)
		if kind == 0 {
			break
		}
		if n < len(parts)-1 {
			continue
		}
		if kind != unix.S_IFDIR {
			return r.line(path)
		}
		// An emptied directory at the name leaves the ref to the packed file.
		if _, err := r.directory(path); err != nil {
			return "", err
		}
	}
	if own {
		return "", domain.ErrIdentity
	}
	return r.packed(common, name)
}

// packed finds name among the packed refs. A file with anything in it that Git
// does not write there is not read from.
func (r *gitMetadataReader) packed(common, name string) (string, error) {
	data, err := r.upTo(filepath.Join(common, "packed-refs"), gitPackedBytes)
	if err != nil {
		return "", err
	}
	text, whole := strings.CutSuffix(string(data), "\n")
	if !whole {
		return "", domain.ErrIdentity
	}
	found := ""
	for line := range strings.SplitSeq(text, "\n") {
		// The header, and the commit under an annotated tag.
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "^") {
			continue
		}
		id, ref, ok := strings.Cut(line, " ")
		if !ok || !gitObjectID(id) || ref == "" || ref == name && found != "" {
			return "", domain.ErrIdentity
		}
		if ref == name {
			found = id
		}
	}
	if found == "" {
		return "", domain.ErrIdentity
	}
	return found, nil
}
