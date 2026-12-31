//go:build darwin || linux

package fresh

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

func TestSessionNilIsUnconfirmedAndClosesClean(t *testing.T) {
	var s *Session
	if err := s.Verify(); err == nil || err.Error() != claimText {
		t.Fatal("nil claim verified", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := new(Session).Verify(); err == nil || err.Error() != claimText {
		t.Fatal("unacquired claim verified", err)
	}
}

func TestSessionVerifyDetectsReplacementAndCloseStillReleases(t *testing.T) {
	move := func(t *testing.T, path string) {
		t.Helper()
		if err := os.Rename(path, path+".retained"); err != nil {
			t.Fatal(err)
		}
	}
	for name, change := range map[string]func(*testing.T, profile.Root){
		"replaced root": func(t *testing.T, r profile.Root) {
			move(t, r.Path)
			if err := os.Mkdir(r.Path, 0700); err != nil {
				t.Fatal(err)
			}
		},
		"re-linked root": func(t *testing.T, r profile.Root) {
			move(t, r.Path)
			if err := os.Symlink(r.Path+".retained", r.Path); err != nil {
				t.Fatal(err)
			}
		},
		"replaced claim": func(t *testing.T, r profile.Root) {
			claim := filepath.Join(r.Path, "fresh-session.claim")
			move(t, claim)
			if err := os.WriteFile(claim, nil, 0600); err != nil {
				t.Fatal(err)
			}
		},
		"second link": func(t *testing.T, r profile.Root) {
			if err := os.Link(filepath.Join(r.Path, "fresh-session.claim"), r.Path+"-second"); err != nil {
				t.Fatal(err)
			}
		},
		"changed mode": func(t *testing.T, r profile.Root) {
			if err := os.Chmod(filepath.Join(r.Path, "chat-lifecycle.claim"), 0640); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := claimRoot(t, legacyClaims...)
			s, err := Acquire(context.Background(), root, "generation")
			if err != nil {
				t.Fatal(err)
			}
			held := append([]*os.File(nil), s.held...)
			change(t, root)
			if err = s.Verify(); err == nil || err.Error() != claimText {
				t.Fatal("lost claim verified", err)
			}
			first := s.Close()
			if first == nil || first.Error() != claimText {
				t.Fatal("lost claim closed clean", first)
			}
			if again := s.Close(); again != first {
				t.Fatal("close outcome changed", again)
			}
			for _, f := range held {
				if _, err := f.Stat(); err == nil {
					t.Fatal("descriptor retained", f.Name())
				}
			}
		})
	}
}

// The race detector fails this if Verify stops taking the claim's mutex.
func TestSessionVerifyIsSafeAgainstClose(t *testing.T) {
	s, err := Acquire(context.Background(), claimRoot(t), "generation")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for s.Verify() == nil {
		}
	}()
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	<-done
}
