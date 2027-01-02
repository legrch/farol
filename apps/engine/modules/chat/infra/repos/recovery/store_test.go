//go:build darwin || linux

package recovery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
)

// A failed store returns a nil owner, never a typed nil the service would
// close.
func TestStoresReturnNoOwnerOnFailure(t *testing.T) {
	absent := recovery.RecoveryRoot{
		Path:      filepath.Join(t.TempDir(), "absent"),
		ProfileID: "p1",
		Device:    1,
		Inode:     2,
		OwnerUID:  501,
		Mode:      0700,
	}
	ctx := context.Background()
	if h, err := (Stores{}).OpenHandoffs(ctx, repoport.OpenHandoffsParams{
		Profile: recovery.RecoveryProfile{
			ProfileID: "p1",
			Root:      filepath.Dir(absent.Path),
			Device:    1,
			Inode:     1,
		},
		Chat: absent,
	}); h != nil || err == nil {
		t.Fatalf("Handoffs = %v, %v", h, err)
	}
}

// The adapters hand the store the roots they were given: it opens over the real
// ones and refuses a crossed one.
func TestAdaptersPassQualifiedRootsToTheStore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	chat := filepath.Join(parent, "chat")
	if err := errors.Join(os.Chmod(parent, 0700), os.Mkdir(chat, 0700)); err != nil {
		t.Fatal(err)
	}
	identity := func(path string) (uint64, uint64) {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		s := info.Sys().(*syscall.Stat_t)
		return uint64(s.Dev), s.Ino
	}
	p := recovery.RecoveryProfile{
		ProfileID: "p1",
		Root:      parent,
	}
	p.Device, p.Inode = identity(parent)
	c := recovery.RecoveryRoot{
		Path:      chat,
		ProfileID: "p1",
		OwnerUID:  uint32(os.Geteuid()),
		Mode:      0700,
	}
	c.Device, c.Inode = identity(chat)
	crossed := c
	crossed.Inode++

	open := func(c recovery.RecoveryRoot) (interface {
		Close() error
	}, error) {
		return (Stores{}).OpenHandoffs(ctx, repoport.OpenHandoffsParams{
			Profile: p,
			Chat:    c,
		})
	}
	owner, err := open(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	var refused *handoffrepo.Failure
	if _, err := open(crossed); !errors.As(err, &refused) || refused.Code != handoffrepo.Refused {
		t.Fatalf("a crossed root = %v", err)
	}
}

func TestHandoffRootsBindTheSelectedParentAndChat(t *testing.T) {
	roots := handoffRoots(recovery.RecoveryProfile{
		ProfileID: "p1",
		Root:      "/p",
		Device:    1,
		Inode:     2,
	}, recovery.RecoveryRoot{
		Path:     "/p/chat",
		Device:   1,
		Inode:    4,
		OwnerUID: 501,
	})
	want := handoffrepo.Roots{
		ProfileID: "p1",
		Parent: handoffrepo.Root{
			Path: "/p",
			Identity: journal.Root{
				Device:   1,
				Inode:    2,
				OwnerUID: 501,
			},
		},
		Chat: handoffrepo.Root{
			Path: "/p/chat",
			Identity: journal.Root{
				Device:   1,
				Inode:    4,
				OwnerUID: 501,
			},
		},
	}
	if roots != want {
		t.Fatalf("roots = %+v", roots)
	}
}
