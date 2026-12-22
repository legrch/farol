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

	"github.com/legrch/farol/modules/chat/app/port"
	handoffpolicy "github.com/legrch/farol/modules/chat/app/services/handoff"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
)

// A failed store returns a nil owner, never a typed nil the service would
// close.
func TestStoresReturnNoOwnerOnFailure(t *testing.T) {
	absent := port.RecoveryRoot{Path: filepath.Join(t.TempDir(), "absent"), ProfileID: "p1", Device: 1, Inode: 2, OwnerUID: 501, Mode: 0700}
	ctx := context.Background()
	if j, err := NewStores(handoffpolicy.RecordValidator{}).Journal(ctx, absent); j != nil || err == nil {
		t.Fatalf("Journal = %v, %v", j, err)
	}
	if r, err := NewStores(handoffpolicy.RecordValidator{}).Results(ctx, absent, port.JournalScope{ProfileID: "p1", BackendGeneration: "g"}); r != nil || err == nil {
		t.Fatalf("Results = %v, %v", r, err)
	}
	if h, err := NewStores(handoffpolicy.RecordValidator{}).Handoffs(ctx, port.RecoveryProfile{ProfileID: "p1", Root: filepath.Dir(absent.Path), Device: 1, Inode: 1}, absent); h != nil || err == nil {
		t.Fatalf("Handoffs = %v, %v", h, err)
	}
	if a, b := NewStores(handoffpolicy.RecordValidator{}).Gate(), NewStores(handoffpolicy.RecordValidator{}).Gate(); a == nil || a == b {
		t.Fatal("each owner needs its own gate")
	}
}

// Every adapter hands its rules to the store: over one real private root the
// store refuses missing rules as Invalid before it looks at the disk, and
// judges the disk once it has them.
func TestAdaptersHandTheirRulesToTheStore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	scope := port.JournalScope{ProfileID: "p1", BackendGeneration: "g"}
	binding := port.HandoffBinding{ProfileID: "p1", BackendGeneration: "g"}
	for name, open := range map[string]func(port.HandoffRules, port.RecoveryProfile, port.RecoveryRoot) error{
		"closed": func(r port.HandoffRules, p port.RecoveryProfile, c port.RecoveryRoot) error {
			_, err := NewJournals(r).Handoff(ctx, p, c, scope, false)
			return err
		},
		"interrupted": func(r port.HandoffRules, p port.RecoveryProfile, c port.RecoveryRoot) error {
			_, err := NewJournals(r).Handoff(ctx, p, c, scope, true)
			return err
		},
		"acknowledged": func(r port.HandoffRules, p port.RecoveryProfile, c port.RecoveryRoot) error {
			b := binding
			b.ParentRoot = port.JournalRoot{Device: p.Device, Inode: p.Inode, OwnerUID: c.OwnerUID}
			b.ChatRoot = port.JournalRoot{Device: c.Device, Inode: c.Inode, OwnerUID: c.OwnerUID}
			b.BuildID, b.HostLifetimeID, b.ChildLaunchID = "build", "host", "child"
			_, err := NewJournals(r).Acknowledged(ctx, p, c, b, "handoff")
			return err
		},
		"preserved": func(r port.HandoffRules, p port.RecoveryProfile, c port.RecoveryRoot) error {
			_, err := NewPreservedJournals(r).Handoff(ctx, p, c, scope)
			return err
		},
		"terminated": func(r port.HandoffRules, p port.RecoveryProfile, c port.RecoveryRoot) error {
			_, err := NewTerminatedHandoffs(r).Handoff(ctx, p, c, scope)
			return err
		},
		"store": func(r port.HandoffRules, p port.RecoveryProfile, c port.RecoveryRoot) error {
			s, err := NewStores(r).Handoffs(ctx, p, c)
			if err == nil {
				err = s.Close()
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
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
			p := port.RecoveryProfile{ProfileID: "p1", Root: parent}
			p.Device, p.Inode = identity(parent)
			c := port.RecoveryRoot{Path: chat, ProfileID: "p1", OwnerUID: uint32(os.Geteuid()), Mode: 0700}
			c.Device, c.Inode = identity(chat)
			invalid := func(err error) bool {
				var f *handoffrepo.Failure
				return errors.As(err, &f) && f.Code == handoffrepo.Invalid
			}
			if err := open(nil, p, c); !invalid(err) {
				t.Fatalf("missing rules: %v", err)
			}
			if err := open(handoffpolicy.RecordValidator{}, p, c); invalid(err) {
				t.Fatalf("supplied rules never reached the store: %v", err)
			}
		})
	}
}
