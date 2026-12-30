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

func TestNeverDispatchedHandoffKeepsHostAndSuccessorFences(t *testing.T) {
	for _, name := range []string{"before-ACK", "crossed-ACK", "unknown-terminal", "forced-stop", "cross-build", "missing-drain", "old-host", "old-child", "cross-root", "receipt-change"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			b := binding()
			origin := &fixtureOrigin{receipt: cancelledReceipt(b)}
			m := &memoryStore{}
			s, _ := New(m)
			p, err := captured(s, ctx, b, "handoff", origin)
			if err != nil {
				t.Fatal(err)
			}
			if name == "before-ACK" {
				if err := observe(ctx, s, terminal(*p, [32]byte{1})); !errors.Is(err, Refused) || m.calls != 1 {
					t.Fatal("missing host ACK accepted", err)
				}
				return
			}
			d, err := acked(s, ctx, handoff.ACK{Publication: *p})
			if err != nil {
				t.Fatal(err)
			}
			if name == "receipt-change" {
				bad := handoff.CopyRecord(*m.head.Record)
				bad.Stage = handoff.Terminated
				event := terminal(*p, d)
				bad.Terminal = &event
				bad.Receipt.Write.Turns[0].Binding.TaskEpoch++
				if err := bad.Validate(); err != nil {
					t.Fatal("fixture must otherwise be admissible", err)
				}
				if err := bad.ValidateTransition(m.head.Record, d); !errors.Is(err, Refused) {
					t.Fatal("original receipt replaced", err)
				}
				return
			}
			event := terminal(*p, d)
			switch name {
			case "crossed-ACK":
				event.KnownACKDigest[0]++
			case "unknown-terminal":
				event.Kind = "EOF"
			case "forced-stop":
				event.StopMode = handoff.ForcedStop
			}
			if name == "crossed-ACK" || name == "unknown-terminal" || name == "forced-stop" {
				if err := observe(ctx, s, event); err == nil || m.calls != 2 {
					t.Fatal("unclean terminal accepted", err)
				}
				return
			}
			if err := observe(ctx, s, event); err != nil {
				t.Fatal(err)
			}
			c := consumption()
			switch name {
			case "cross-build":
				c.NextBinding.BuildID = "other"
			case "missing-drain":
				c.PreviousHostDrainConfirmed = false
			case "old-host":
				c.NextBinding.HostLifetimeID = b.HostLifetimeID
			case "old-child":
				c.NextBinding.ChildLaunchID = b.ChildLaunchID
			case "cross-root":
				c.NextBinding.ChatRoot.Inode++
			}
			if next, err := consumeOnce(s, ctx, *p, c); next != nil || !errors.Is(err, Refused) || m.calls != 3 {
				t.Fatal("unsafe successor accepted", err)
			}
		})
	}
}
