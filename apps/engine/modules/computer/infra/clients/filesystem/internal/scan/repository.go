package scan

import (
	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
)

// searchStore is a repository's own directory met by the walk.
type searchStore struct {
	parts []string
	rules []searchIgnoreRule
	depth int
}

// searchStores walks the repository stores after everything else under the
// selected directory. They sort first by name, and their own text could fill
// the result before the sources are read.
func (s *Search) searchStores() error {
	s.inStore = true
	defer func() { s.inStore = false }()
	for next := 0; next < len(s.stores); next++ {
		if err := s.checkpoint(); err != nil {
			return err
		}
		if s.stop {
			break
		}
		kept := s.mark()
		err := s.reach(s.stores[next])
		if s.gap(err) {
			s.drop(kept)
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// reach walks one store from the root, as it is now.
func (s *Search) reach(target searchStore) error {
	last := len(target.parts) - 1
	parent, err := walk.Walk(s.Root, target.parts[:last])
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	var listed unix.Stat_t
	if unix.Fstatat(parent, target.parts[last], &listed, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return walk.Refusal("WORKSPACE_RACE_DETECTED")
	}
	return s.descend(parent, target.parts[last], listed, target.parts, target.rules, target.depth)
}
