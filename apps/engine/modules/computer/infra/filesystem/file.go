package filesystem

import (
	"bytes"
	"errors"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"golang.org/x/sys/unix"
)

// readSearchBytes verifies both the opened object and its current directory
// entry after reading. It shares regular/stable/no-follow mechanics with Read.
func (s *searchScan) readSearchBytes(parent int, name string, ceiling int, explicit bool) ([]byte, error) {
	fd, before, err := regular(parent, name)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	if s.scratch != nil && !scratchOpenedMatches(s.root, parent, fd, *s.scratch) {
		return nil, refusal("WORKSPACE_RACE_DETECTED")
	}
	allowed, err := s.allowBytes(before.Size, ceiling, explicit)
	if err != nil || !allowed {
		return nil, err
	}
	raw := make([]byte, int(before.Size))
	for n := 0; n < len(raw); {
		if err := s.checkpoint(); err != nil {
			return nil, err
		}
		if s.stop {
			return nil, nil
		}
		read, err := unix.Pread(fd, raw[n:], int64(n))
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || read == 0 {
			return nil, refusal("WORKSPACE_RACE_DETECTED")
		}
		n += read
	}
	// A read that is then discarded is still charged.
	s.bytes += len(raw)
	if s.workspace.afterRead != nil {
		s.workspace.afterRead()
	}
	after, err := stat(fd)
	var current unix.Stat_t
	if err != nil || !stable(before, after) || after.Nlink != 1 || unix.Fstatat(parent, name, &current, unix.AT_SYMLINK_NOFOLLOW) != nil || !stable(before, current) || current.Nlink != 1 || s.scratch != nil && !scratchOpenedMatches(s.root, parent, fd, *s.scratch) {
		return nil, refusal("WORKSPACE_RACE_DETECTED")
	}
	return raw, nil
}

// Both content and ignore metadata use this monotonic request byte budget.
func (s *searchScan) allowBytes(size int64, ceiling int, explicit bool) (bool, error) {
	if size < 0 {
		return false, refusal("WORKSPACE_RACE_DETECTED")
	}
	if size > int64(ceiling) {
		if explicit {
			return false, refusal("WORKSPACE_FILE_TOO_LARGE")
		}
		s.result.ScanLimited = true
		return false, nil
	}
	if size > int64(searchTotalBytes-s.bytes) {
		s.result.ScanLimited, s.result.Unshown.StoppedEarly = true, true
		s.stop = true
		return false, nil
	}
	return true, nil
}

func (s *searchScan) file(parent int, name, path string, explicit bool) error {
	if err := s.checkpoint(); err != nil {
		return err
	}
	if s.stop {
		return nil
	}
	raw, err := s.readSearchBytes(parent, name, searchFileBytes, explicit)
	if err != nil || raw == nil {
		// Neither refused nor stopped: the file is over the size a search reads.
		if err == nil && !s.stop {
			s.unshown().TooLarge++
		}
		return err
	}
	if bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
		if explicit {
			return refusal("WORKSPACE_NOT_TEXT")
		}
		s.unshown().NotText++
		return nil
	}
	return s.lines(path, raw)
}

// lines matches text where it was read: a copy of it, or of a whole line, would
// hold the file twice.
func (s *searchScan) lines(path string, text []byte) error {
	// Empty input has no lines, and a final LF does not create a phantom hit.
	for number := uint64(1); len(text) != 0; number++ {
		if err := s.checkpoint(); err != nil {
			return err
		}
		if s.stop {
			break
		}
		line, rest, _ := bytes.Cut(text, []byte("\n"))
		text = rest
		line = bytes.TrimSuffix(line, []byte("\r"))
		location, err := s.match(line)
		if err != nil {
			return err
		}
		if location == nil {
			continue
		}
		excerpt, truncated := searchExcerpt(line, location[0], location[1])
		match := store.SearchMatch{Path: path, Line: number, Text: excerpt, Truncated: truncated}
		// Charge using the active ASCII-escaped JSON shape, reserving the envelope.
		charge := searchMatchBytes(match)
		if len(s.result.Matches) == searchMatches || charge > searchOutputBytes-s.output {
			s.result.ResultLimited = true
			s.stop = true
			break
		}
		s.output += charge
		s.result.Matches = append(s.result.Matches, match)
	}
	return nil
}
