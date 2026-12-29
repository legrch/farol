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

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
)

// A failed store returns a nil owner, never a typed nil the service would
// close.
func TestStoresReturnNoOwnerOnFailure(t *testing.T) {
	absent := recovery.RecoveryRoot{Path: filepath.Join(t.TempDir(), "absent"), ProfileID: "p1", Device: 1, Inode: 2, OwnerUID: 501, Mode: 0700}
	ctx := context.Background()
	if j, err := (Stores{}).Journal(ctx, absent); j != nil || err == nil {
		t.Fatalf("Journal = %v, %v", j, err)
	}
	if r, err := (Stores{}).Results(ctx, absent, journal.Scope{ProfileID: "p1", BackendGeneration: "g"}); r != nil || err == nil {
		t.Fatalf("Results = %v, %v", r, err)
	}
	if h, err := (Stores{}).Handoffs(ctx, recovery.RecoveryProfile{ProfileID: "p1", Root: filepath.Dir(absent.Path), Device: 1, Inode: 1}, absent); h != nil || err == nil {
		t.Fatalf("Handoffs = %v, %v", h, err)
	}
	if a, b := (Stores{}).Gate(), (Stores{}).Gate(); a == nil || a == b {
		t.Fatal("each owner needs its own gate")
	}
}

// The adapters hand the store the roots they were given: it opens over the real
// ones and refuses a crossed one. What the other journals ask of a chain is
// covered by tests/integration/recovery.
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
	p := recovery.RecoveryProfile{ProfileID: "p1", Root: parent}
	p.Device, p.Inode = identity(parent)
	c := recovery.RecoveryRoot{Path: chat, ProfileID: "p1", OwnerUID: uint32(os.Geteuid()), Mode: 0700}
	c.Device, c.Inode = identity(chat)
	crossed := c
	crossed.Inode++

	// The store comes first: it makes the claim that the inspection reads.
	for _, open := range []func(recovery.RecoveryRoot) (interface{ Close() error }, error){
		func(c recovery.RecoveryRoot) (interface{ Close() error }, error) {
			return (Stores{}).Handoffs(ctx, p, c)
		},
		func(c recovery.RecoveryRoot) (interface{ Close() error }, error) {
			return (PreservedJournals{}).Handoff(ctx, p, c, journal.Scope{ProfileID: "p1", BackendGeneration: "g"})
		},
	} {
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
}
