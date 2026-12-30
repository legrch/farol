package handoff

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestProofFailureCannotReplay(t *testing.T) {
	s, _, p := terminated(t)
	next, err := consumeOnce(s, context.Background(), p, consumption())
	if err != nil {
		t.Fatal(err)
	}
	copyOfNext := *next
	sentinel := errors.New("constructor failed")
	if err = next.WithRetirement(context.Background(), func(*journal.RetirementReceipt) error { return sentinel }); err != sentinel {
		t.Fatal(err)
	}
	if err = copyOfNext.WithRetirement(context.Background(), func(*journal.RetirementReceipt) error { return nil }); err != Refused {
		t.Fatal("failed launch replay", err)
	}
}
func TestInvalidSuccessorAndReplay(t *testing.T) {
	for _, name := range []string{"old-generation", "missing-generation", "cross-profile", "missing-attempt"} {
		t.Run(name, func(t *testing.T) {
			s, m, p := terminated(t)
			c := consumption()
			switch name {
			case "old-generation":
				c.Next.BackendGeneration = p.Binding.BackendGeneration
			case "missing-generation":
				c.Next.BackendGeneration = ""
			case "cross-profile":
				c.Next.ProfileID = "other"
			case "missing-attempt":
				c.AttemptID = ""
			}
			if proof, err := consumeOnce(s, context.Background(), p, c); err == nil || proof != nil || m.calls != 3 {
				t.Fatal("bad successor", err)
			}
		})
	}
}
func TestSuccessorRequiresExactNewHostAndRoots(t *testing.T) {
	for _, name := range []string{"missing-binding", "old-host", "old-child", "cross-parent", "cross-chat", "cross-generation"} {
		t.Run(name, func(t *testing.T) {
			s, m, p := terminated(t)
			c := consumption()
			switch name {
			case "missing-binding":
				c.NextBinding = handoff.Binding{}
			case "old-host":
				c.NextBinding.HostLifetimeID = p.Binding.HostLifetimeID
			case "old-child":
				c.NextBinding.ChildLaunchID = p.Binding.ChildLaunchID
			case "cross-parent":
				c.NextBinding.ParentRoot.Inode++
			case "cross-chat":
				c.NextBinding.ChatRoot.Inode++
			case "cross-generation":
				c.NextBinding.BackendGeneration = "other"
			}
			if proof, err := consumeOnce(s, context.Background(), p, c); err == nil || proof != nil || m.calls != 3 {
				t.Fatal("crossed next binding admitted", err)
			}
		})
	}
}

func TestPersistedTerminalCannotReplaceIndependentHostDrainWitness(t *testing.T) {
	_, disk, publication := terminated(t)
	// Recorder bytes survive, but its result was lost before trusted host drain.
	// A fresh service sees valid-looking terminal without any UNKNOWN marker.
	fresh, err := New(disk)
	if err != nil {
		t.Fatal(err)
	}
	attempt := consumption()
	attempt.PreviousHostDrainConfirmed = false
	if proof, err := consumeOnce(fresh, context.Background(), publication, attempt); !errors.Is(err, Refused) || proof != nil {
		t.Fatal("unknown host completion minted successor", err)
	}
	if disk.calls != 3 {
		t.Fatal("unknown host completion appended")
	}
}

func TestCrossBuildEmptyChainKeepsBuildsAndOneShotProof(t *testing.T) {
	ctx := context.Background()
	m := &memoryStore{}
	s, _ := New(m)
	b := binding()
	for cycle := 1; cycle <= 2; cycle++ {
		original := receipt(b)
		p := terminateReceipt(t, s, b, fmt.Sprintf("handoff-%d", cycle), original)
		c := consumption()
		c.NextBinding = b
		c.NextBinding.BuildID = fmt.Sprintf("build-%d", cycle+1)
		c.NextBinding.BackendGeneration = fmt.Sprintf("generation-%d", cycle+1)
		c.NextBinding.HostLifetimeID = fmt.Sprintf("host-%d", cycle+1)
		c.NextBinding.ChildLaunchID = fmt.Sprintf("child-%d", cycle+1)
		c.Next.BackendGeneration, c.AttemptID = c.NextBinding.BackendGeneration, fmt.Sprintf("attempt-%d", cycle+1)
		successor, err := consumeOnce(s, ctx, p, c)
		if err != nil || successor == nil || successor.Scope() != c.Next {
			t.Fatal("empty cross-build successor refused", err)
		}
		if !m.head.EmptyRetirementChain || m.head.Record.Publication != p || m.head.Record.Consumption.NextBinding != c.NextBinding || m.head.Record.Version != 1 {
			t.Fatal("cross-build consumption changed provenance or format")
		}
		if err := successor.WithRetirement(ctx, func(got *journal.RetirementReceipt) error {
			if !journal.SameRetirement(got.Write, original.Write) || got.PublicationDigest != original.PublicationDigest {
				t.Fatal("successor rewrote original receipt")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := successor.WithRetirement(ctx, func(*journal.RetirementReceipt) error { t.Fatal("replayed proof"); return nil }); err != Refused {
			t.Fatal("cross-build proof replay", err)
		}
		calls := m.calls
		fresh, _ := New(m)
		if got, err := consumeOnce(fresh, ctx, p, c); got != nil || err != Refused || m.calls != calls {
			t.Fatal("cross-build consumption replay", err)
		}
		b, s = c.NextBinding, fresh
	}
}

func TestCrossBuildConsumeRefusesNonemptyCurrentOrAncestorBeforePublication(t *testing.T) {
	for _, kind := range []string{"cancelled", "completed", "cancelled-ancestor", "completed-ancestor", "missing-prefix"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			m := &memoryStore{}
			s, _ := New(m)
			b := binding()
			value := cancelledReceipt(b)
			if strings.HasPrefix(kind, "completed") {
				value = completedReceipt(b)
			} else if kind == "missing-prefix" {
				value = receipt(b)
			}
			p := terminateReceipt(t, s, b, "handoff-1", value)
			c := consumption()
			if strings.HasSuffix(kind, "ancestor") {
				if _, err := consumeOnce(s, ctx, p, c); err != nil {
					t.Fatal("same-build nonempty consumption refused", err)
				}
				b = c.NextBinding
				p = terminateReceipt(t, s, b, "handoff-2", receipt(b))
				c.Next.BackendGeneration, c.NextBinding.BackendGeneration = "generation-3", "generation-3"
				c.NextBinding.HostLifetimeID, c.NextBinding.ChildLaunchID, c.AttemptID = "host-3", "child-3", "attempt-3"
			}
			if kind == "missing-prefix" {
				m.head.EmptyRetirementChain = false
			}
			c.NextBinding.BuildID = "new-build"
			before, calls := m.head.Digest, m.calls
			fresh, _ := New(m)
			if got, err := consumeOnce(fresh, ctx, p, c); got != nil || err != Refused || m.calls != calls || m.fenced || m.head.Digest != before {
				t.Fatal("incompatible prefix published or became unknown", err)
			}
		})
	}
}

func TestCrossBuildConsumeUnknownNeverAdmitsAnotherBuild(t *testing.T) {
	for _, fault := range []string{"error", "nil", "digest", "record", "crossed-digest", "prefix", "cancel"} {
		t.Run(fault, func(t *testing.T) {
			s, m, p := terminated(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx = context.WithValue(ctx, cancelKey{}, context.CancelFunc(cancel))
			c := consumption()
			c.NextBinding.BuildID = "new-build"
			m.fault = fault
			if got, err := consumeOnce(s, ctx, p, c); got != nil || err != Unknown {
				t.Fatal("unknown cross-build consumption minted proof", err)
			}
			calls := m.calls
			m.fault = ""
			fresh, _ := New(m)
			c.NextBinding.BuildID = "another-build"
			if got, err := consumeOnce(fresh, context.Background(), p, c); got != nil || err != Unknown || m.calls != calls || !m.fenced {
				t.Fatal("new build erased uncertainty", err)
			}
		})
	}
}
