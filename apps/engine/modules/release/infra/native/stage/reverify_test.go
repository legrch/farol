//go:build unix

package stage

import (
	"context"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestRecheckKeptArchive(t *testing.T) {
	root, handle := retained(t, content)
	if err := New().Recheck(context.Background(), root, handle, archiveOf(content)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(handle, []byte(strings.ToUpper(content)), 0o600); err != nil {
		t.Fatal(err)
	}
	expect(t, New().Recheck(context.Background(), root, handle, archiveOf(content)), selection.PackageMismatch, false)
	holdsText(t, handle, strings.ToUpper(content))
}

func TestRecheckUncertainLeavesFiles(t *testing.T) {
	for name, fault := range map[string]func(*testing.T, *Stage, string){
		"name replaced while reading": func(t *testing.T, s *Stage, handle string) {
			read := s.system.read
			s.system.read = func(fd int, p []byte, at int64) (int, error) {
				if err := os.WriteFile(handle+".new", []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(handle+".new", handle); err != nil {
					t.Fatal(err)
				}
				return read(fd, p, at)
			}
		},
		"read failed": func(_ *testing.T, s *Stage, _ string) {
			s.system.read = func(int, []byte, int64) (int, error) { return 0, unix.EIO }
		},
		"close failed": func(_ *testing.T, s *Stage, _ string) {
			s.system.close = func(f *os.File) error { _ = f.Close(); return unix.EIO }
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, handle := retained(t, content)
			s := New()
			fault(t, s, handle)
			expect(t, s.Recheck(context.Background(), root, handle, archiveOf(content)), selection.Interrupted, true)
			holdsText(t, handle, content)
		})
	}
	root, handle := retained(t, content)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	expect(t, New().Recheck(ctx, root, handle, archiveOf(content)), selection.Interrupted, true)
	holdsText(t, handle, content)
}
