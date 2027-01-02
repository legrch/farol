package scan

import (
	"bytes"
	"errors"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
	"github.com/legrch/farol/pkg/descriptor"
)

// readSearchBytes verifies both the opened object and its current directory
// entry after reading. It shares regular/stable/no-follow mechanics with Read.
func (s *Search) readSearchBytes(parent int, name string, ceiling int, explicit bool) ([]byte, error) {
	fd, before, err := walk.Regular(parent, name)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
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
			return nil, walk.Refusal("WORKSPACE_RACE_DETECTED")
		}
		n += read
	}
	// A read that is then discarded is still charged.
	s.bytes += len(raw)
	if s.AfterRead != nil {
		s.AfterRead()
	}
	after, err := descriptor.Stat(fd)
	var current unix.Stat_t
	if err != nil || !walk.Stable(before, after) || after.Nlink != 1 || unix.Fstatat(parent, name, &current, unix.AT_SYMLINK_NOFOLLOW) != nil || !walk.Stable(before, current) || current.Nlink != 1 {
		return nil, walk.Refusal("WORKSPACE_RACE_DETECTED")
	}
	return raw, nil
}

// Both content and ignore metadata use this monotonic request byte budget.
func (s *Search) allowBytes(size int64, ceiling int, explicit bool) (bool, error) {
	if size < 0 {
		return false, walk.Refusal("WORKSPACE_RACE_DETECTED")
	}
	if size > int64(ceiling) {
		if explicit {
			return false, walk.Refusal("WORKSPACE_FILE_TOO_LARGE")
		}
		s.Result.ScanLimited = true
		return false, nil
	}
	if size > int64(searchTotalBytes-s.bytes) {
		s.Result.ScanLimited, s.Result.Unshown.StoppedEarly = true, true
		s.stop = true
		return false, nil
	}
	return true, nil
}

// File searches one file. An explicit one was named by the request.
func (s *Search) File(parent int, name, path string, explicit bool) error {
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
			return walk.Refusal("WORKSPACE_NOT_TEXT")
		}
		s.unshown().NotText++
		return nil
	}
	return s.lines(path, raw)
}

// lines matches text where it was read: a copy of it, or of a whole line, would
// hold the file twice.
func (s *Search) lines(path string, text []byte) error {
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
		match := workspace.Match{
			Path:      path,
			Line:      number,
			Text:      excerpt,
			Truncated: truncated,
		}
		// Charge using the active ASCII-escaped JSON shape, reserving the envelope.
		charge := searchMatchBytes(match)
		if len(s.Result.Matches) == searchMatches || charge > searchOutputBytes-s.output {
			s.Result.ResultLimited = true
			s.stop = true
			break
		}
		s.output += charge
		s.Result.Matches = append(s.Result.Matches, match)
	}
	return nil
}
