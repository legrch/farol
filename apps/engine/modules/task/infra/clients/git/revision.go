//go:build darwin || linux

package git

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/domain"

	"golang.org/x/sys/unix"
)

const packedBytes = 8 << 20 // some hundred thousand refs

var errReftable = fmt.Errorf("Git reftable ref storage: %w", domain.ErrUnavailable)

// refName admits the names a ref is followed by. Git allows more characters;
// a ref outside these is not followed.
func refName(name string) bool {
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

// objectID is a whole SHA-1 or SHA-256 name in lowercase hexadecimal.
func objectID(line string) bool {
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

// loose refuses a repository that keeps its refs in tables, whose other ref
// files say nothing about where a ref is.
func (r *reader) loose(common string) error {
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
func (r *reader) entry(directory *held, name string) (uint32, error) {
	var s unix.Stat_t
	err := unix.Fstatat(int(directory.file.Fd()), name, &s, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		r.absent = append(r.absent, absent{directory, name})
		return 0, nil
	}
	if err != nil {
		return 0, domain.ErrIdentity
	}
	return uint32(s.Mode) & unix.S_IFMT, nil
}

func (r *reader) line(path string) (string, error) {
	data, err := r.read(path)
	if err != nil {
		return "", err
	}
	return metadataLine(data)
}

// ref is what one ref holds: its own file, or else its packed entry.
func (r *reader) ref(common, name string) (string, error) {
	if !strings.HasPrefix(name, "refs/") || !refName(name) {
		return "", domain.ErrIdentity
	}
	// Git keeps these for each worktree and never packs them.
	own := slices.ContainsFunc([]string{"refs/bisect/", "refs/worktree/", "refs/rewritten/"},
		func(prefix string) bool { return strings.HasPrefix(name, prefix) })
	path := common
	if own {
		path = r.directoryPath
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
func (r *reader) packed(common, name string) (string, error) {
	data, err := r.upTo(filepath.Join(common, "packed-refs"), packedBytes)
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
		if !ok || !objectID(id) || ref == "" || ref == name && found != "" {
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
