//go:build darwin || linux

// Package fresh holds the native claim of a fresh Chat session: a new Chat root
// that never reopens an old journal, and the locks that keep old writers out.
package fresh

import (
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// Session is the held claim of one fresh session. The current Computer owner is
// held by the caller; these additional permanent claims also exclude standalone
// old Chat writers. No old bytes, claim or marker is reset.
type Session struct {
	mu         sync.RWMutex
	root       profile.Root
	held       []*os.File
	names      []string
	identities []unix.Stat_t
	closed     bool
	closeErr   error
}

// Root is the Chat root created for this session. It never changes after Acquire.
func (s *Session) Root() profile.Root { return s.root }

// Verify reports whether every claimed file and directory is still the one that
// was claimed.
func (s *Session) Verify() error {
	if s == nil {
		return errors.New("FRESH_SESSION_CLAIM_UNCONFIRMED")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.held) == 0 {
		// Nothing was acquired, or everything was released.
		return errors.New("FRESH_SESSION_CLAIM_UNCONFIRMED")
	}
	return s.verifyHeld()
}

func (s *Session) verifyHeld() error {
	if s.closed {
		return errors.New("FRESH_SESSION_CLAIM_UNCONFIRMED")
	}
	for n, f := range s.held {
		canonical, err := filepath.EvalSymlinks(s.names[n])
		if err != nil || canonical != s.names[n] {
			return errors.New("FRESH_SESSION_CLAIM_UNCONFIRMED")
		}
		var fd, named unix.Stat_t
		if unix.Fstat(int(f.Fd()), &fd) != nil || unix.Lstat(s.names[n], &named) != nil || fd.Dev != s.identities[n].Dev || fd.Ino != s.identities[n].Ino || named.Dev != fd.Dev || named.Ino != fd.Ino || fd.Uid != uint32(os.Geteuid()) || fd.Mode != s.identities[n].Mode || (uint32(fd.Mode)&unix.S_IFMT == unix.S_IFREG && fd.Nlink != 1) {
			return errors.New("FRESH_SESSION_CLAIM_UNCONFIRMED")
		}
	}
	return nil
}

// Close releases every lock in reverse order of acquisition and keeps the first
// outcome: a claim found lost is released and still reported.
func (s *Session) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.closeErr
	}
	var failures []error
	failures = append(failures, s.verifyHeld())
	for n := len(s.held) - 1; n >= 0; n-- {
		failures = append(failures, s.held[n].Close())
	}
	s.held = nil
	s.closed = true
	s.closeErr = errors.Join(failures...)
	return s.closeErr
}
