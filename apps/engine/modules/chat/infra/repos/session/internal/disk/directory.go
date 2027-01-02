package disk

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Synced holds the directories whose name a store has synced. Its zero value is
// ready.
type Synced struct {
	durable sync.Map
}

// Names lists a directory, none when it is not there.
func Names(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]string, len(entries))
	for i, entry := range entries {
		out[i] = entry.Name()
	}
	return out, nil
}

// Make makes each level from root down to path private, and durable before the
// caller can answer done: the parent of every level not yet synced is synced.
// The root's parent is one of the levels, since an earlier call may have made it
// and failed before syncing it; a directory above that is one only while it is
// not there.
func (s *Synced) Make(disk Disk, root, path string) error {
	var levels []string
	for level := path; level != root; level = filepath.Dir(level) {
		levels = append(levels, level)
	}
	above := filepath.Dir(root)
	levels = append(levels, root, above)
	for level := filepath.Dir(above); level != filepath.Dir(level) && missing(level); level = filepath.Dir(level) {
		levels = append(levels, level)
	}
	for i := len(levels) - 1; i >= 0; i-- {
		level := levels[i]
		absent := missing(level)
		// Above the root only a directory made here is judged.
		if absent || len(level) >= len(root) {
			if err := disk.Directory(level); err != nil {
				return err
			}
		}
		if _, synced := s.durable.Load(level); synced && !absent {
			continue
		}
		parent := filepath.Dir(level)
		// A folder above the root may be a link; inside it none is followed.
		if len(parent) < len(root) {
			resolved, err := filepath.EvalSymlinks(parent)
			if err != nil {
				return err
			}
			parent = resolved
		}
		if err := disk.Durable(parent); err != nil {
			return err
		}
		s.durable.Store(level, true)
	}
	return nil
}

// Forget takes directory and what is under it out of the synced ones.
func (s *Synced) Forget(directory string) {
	s.durable.Range(func(path, _ any) bool {
		if strings.HasPrefix(path.(string), directory) {
			s.durable.Delete(path)
		}
		return true
	})
}

func missing(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}
