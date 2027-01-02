// Package scan searches a tree that the walk package opens.
package scan

import (
	"errors"
	"io"
	"os"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
	"golang.org/x/text/cases"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
	"github.com/legrch/farol/pkg/descriptor"
)

// Directory searches what fd holds and the directories below it.
func (s *Search) Directory(fd int, parts []string, inherited []searchIgnoreRule, depth int) error {
	if err := s.checkpoint(); err != nil {
		return err
	}
	if s.stop {
		return nil
	}
	if depth > searchDepth || s.directories >= searchDirectories {
		s.Result.ScanLimited = true
		return nil
	}
	s.directories++
	before, err := descriptor.Stat(fd)
	if err != nil {
		return walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	rules, err := s.ignoreRules(fd, strings.Join(parts, "/"), inherited)
	if err != nil {
		return err
	}
	// Only the selected directory is at depth 0, and only a named one has a path.
	if depth == 0 && len(parts) > 0 {
		rules = namedFolderRules(rules, parts)
	}
	// Reopen "." rather than Dup: directory offsets must not be shared with an
	// ancestor or another operation (the repeated Markdown discovery invariant).
	copyFD, err := walk.Directory(fd, ".")
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(copyFD), "workspace-search-directory")
	names, overflow, err := s.names(file)
	file.Close()
	if err != nil {
		return err
	}
	if overflow {
		s.Result.ScanLimited = true
	}
	fold := cases.Fold()
	folder := fold.String
	sort.Slice(names, func(i, j int) bool {
		a, b := folder(names[i]), folder(names[j])
		if a == b {
			return names[i] < names[j]
		}
		return a < b
	})
	for _, name := range names {
		if err := s.checkpoint(); err != nil {
			return err
		}
		if s.stop {
			break
		}
		if _, err := walk.Components(name, false, false); err != nil || strings.Contains(name, "/") {
			s.Result.ScanLimited = true
			s.unnamed(fd, name, strings.Join(append(append([]string{}, parts...), name), "/"), rules)
			continue
		}
		target := append(append([]string{}, parts...), name)
		if s.Policy.Denies(target) {
			continue
		}
		path := strings.Join(target, "/")
		if _, err := walk.Components(path, false, false); err != nil {
			s.Result.ScanLimited = true
			s.unnamed(fd, name, path, rules)
			continue
		}
		var listed unix.Stat_t
		if err := unix.Fstatat(fd, name, &listed, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			// A directory that cannot be entered is a gap as a whole.
			if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) || !s.gap(walk.Refusal("WORKSPACE_RACE_DETECTED")) {
				return traversalError(err, "WORKSPACE_RACE_DETECTED")
			}
			continue
		}
		kind := listed.Mode & unix.S_IFMT
		if searchIgnored(rules, path, kind == unix.S_IFDIR) {
			continue
		}
		switch kind {
		case unix.S_IFDIR:
			if strings.EqualFold(name, ".git") {
				s.stores = append(s.stores, searchStore{target, rules, depth + 1})
				continue
			}
			kept := s.mark()
			err := s.descend(fd, name, listed, target, rules, depth+1)
			if s.gap(err) {
				s.drop(kept)
				continue
			}
			if err != nil {
				return err
			}
		case unix.S_IFREG:
			if listed.Nlink != 1 {
				s.Result.ScanLimited = true
				s.unshown().HardLinks++
				continue
			}
			if err := s.File(fd, name, path, false); err != nil && !s.gap(err) {
				return err
			}
		case unix.S_IFLNK:
			s.unshown().Links++
		default:
			s.unshown().Special++
		}
	}
	if depth == 0 {
		if err := s.searchStores(); err != nil {
			return err
		}
	}
	return s.RecheckDirectory(fd, parts, before)
}

// unnamed counts an entry whose name Farol does not take, unless .gitignore
// excludes it.
func (s *Search) unnamed(fd int, name, path string, rules []searchIgnoreRule) {
	var listed unix.Stat_t
	isDirectory := unix.Fstatat(fd, name, &listed, unix.AT_SYMLINK_NOFOLLOW) == nil && listed.Mode&unix.S_IFMT == unix.S_IFDIR
	if !searchIgnored(rules, path, isDirectory) {
		s.unshown().Unnamed++
	}
}

// traversalError is the refusal of code for a failed look into a directory,
// except where the account may not look: below the selected path gap passes
// over that.
func traversalError(err error, code string) error {
	if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) {
		return walk.PathRefusal("target", walk.PermissionDenied)
	}
	return walk.Refusal(code)
}

// descend walks the directory that parent listed under name.
func (s *Search) descend(parent int, name string, listed unix.Stat_t, target []string, rules []searchIgnoreRule, depth int) error {
	child, err := walk.Directory(parent, name)
	if err != nil {
		return err
	}
	defer unix.Close(child)
	if opened, err := descriptor.Stat(child); err != nil || !walk.Stable(listed, opened) {
		return walk.Refusal("WORKSPACE_RACE_DETECTED")
	}
	return s.Directory(child, target, rules, depth)
}

// RecheckDirectory refuses a directory that changed since before.
func (s *Search) RecheckDirectory(fd int, parts []string, before unix.Stat_t) error {
	after, err := descriptor.Stat(fd)
	if err != nil || !walk.Stable(before, after) {
		return walk.Refusal("WORKSPACE_RACE_DETECTED")
	}
	// Rewalk the directory from the retained root: a renamed/replaced subtree
	// cannot disclose results merely because its old descriptor still exists.
	currentFD, err := walk.Walk(s.Root, parts)
	if err != nil {
		return walk.Refusal("WORKSPACE_RACE_DETECTED")
	}
	defer unix.Close(currentFD)
	current, err := descriptor.Stat(currentFD)
	if err != nil || !walk.Stable(before, current) {
		return walk.Refusal("WORKSPACE_RACE_DETECTED")
	}
	return nil
}
func (s *Search) names(reader nameReader) ([]string, bool, error) {
	names := make([]string, 0)
	remaining := searchEntries - s.entries
	if remaining <= 0 {
		return names, true, nil
	}
	for {
		if err := s.checkpoint(); err != nil {
			return nil, false, err
		}
		if s.stop {
			return nil, true, nil
		}
		batch, err := reader.Readdirnames(min(1000, remaining-len(names)+1))
		if len(batch) > remaining-len(names) {
			s.entries = searchEntries
			return nil, true, nil
		}
		names = append(names, batch...)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false, traversalError(err, "WORKSPACE_PATH_REFUSED")
		}
	}
	s.entries += len(names)
	return names, false, nil
}

// nameReader is the part of an open directory that names its entries.
type nameReader interface {
	Readdirnames(int) ([]string, error)
}
