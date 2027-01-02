//go:build darwin || linux

package fresh

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func openRoot(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestShareAdmitsOrdinaryOwnersTogetherAndNoSession(t *testing.T) {
	root := claimRoot(t)
	first, second := openRoot(t, root.Path), openRoot(t, root.Path)
	for _, f := range []*os.File{first, second} {
		if err := Share(context.Background(), int(f.Fd())); err != nil {
			t.Fatal(err)
		}
	}
	acquireRefused(t, root, "generation")
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	acquireRefused(t, root, "generation")
	// Only the descriptor goes, as when a process dies.
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Acquire(context.Background(), root, "generation")
	if err != nil {
		t.Fatal(err)
	}
	if Share(context.Background(), int(openRoot(t, root.Path).Fd())) == nil {
		t.Fatal("ordinary owner joined a live session")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestShareRefusesOnlyARootOfSessions(t *testing.T) {
	session := "fresh-" + strings.Repeat("a", 64)
	for name, tc := range map[string]struct {
		legacy    []string
		directory string
		file      string
		refused   bool
	}{
		"unused":                        {},
		"session claim":                 {file: "fresh-session.claim", refused: true},
		"session directory":             {directory: session, refused: true},
		"short name":                    {directory: session[:69]},
		"other name of the same length": {directory: "fresh-" + strings.Repeat("z", 64)},
		"session name on a file":        {file: session},
		"beside the handoff claim":      {legacy: []string{"chat-handoff.claim"}, file: "fresh-session.claim"},
		"beside the lifecycle claim":    {legacy: []string{"chat-lifecycle.claim"}, file: "fresh-session.claim"},
		"beside the results claim": {
			legacy:    []string{filepath.Join("chat-results", "chat-results.claim")},
			directory: session,
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := claimRoot(t, tc.legacy...)
			if tc.directory != "" {
				if err := os.Mkdir(filepath.Join(root.Path, tc.directory), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.file != "" {
				if err := os.WriteFile(filepath.Join(root.Path, tc.file), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			err := Share(context.Background(), int(openRoot(t, root.Path).Fd()))
			if (err != nil) != tc.refused {
				t.Fatal("unexpected admission", err)
			}
		})
	}
}

func TestShareRefusesWhenItCannotLookThroughTheRoot(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if Share(cancelled, int(openRoot(t, claimRoot(t).Path).Fd())) == nil {
		t.Fatal("cancelled look admitted an owner")
	}
	if err := Share(context.Background(), -1); err != unix.EBADF {
		t.Fatal("closed descriptor admitted", err)
	}
}
