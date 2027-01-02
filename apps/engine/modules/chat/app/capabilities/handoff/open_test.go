package handoff

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// journalOpenings records what the handoff owner asked the journal to do.
type journalOpenings struct {
	creates  int
	succeeds int
	scope    journal.Scope
	proof    repoport.CleanRetirement
	fail     error
}

func (j *journalOpenings) CreateJournal(context.Context) error {
	j.creates++
	return j.fail
}

func (j *journalOpenings) SucceedJournal(_ context.Context, p repoport.SucceedJournalParams) error {
	j.succeeds++
	j.scope, j.proof = p.Next, p.Origin
	return j.fail
}

// identities answers the identity a test chooses.
type identities func() (string, error)

func (i identities) NewID() (string, error) {
	return i()
}

// loadStore answers Load with a fixed head and error.
type loadStore struct {
	*memoryStore
	answer *handoff.Head
	err    error
}

func (s loadStore) LoadHandoff(context.Context) (*handoff.Head, error) { return s.answer, s.err }

func openStart(mode handoff.StoreMode) handoff.Start {
	return handoff.Start{
		Mode:                       mode,
		Binding:                    consumption().NextBinding,
		PreviousHostDrainConfirmed: true,
	}
}

// open opens journal over s under the test's one attempt identity and counts
// how often it was asked for.
func open(s *Capability, records *journalOpenings, attempts *int, start handoff.Start) (*Origin, error) {
	return s.Open(context.Background(), OpenParams{
		Opening: records,
		IDs: identities(func() (string, error) {
			*attempts++
			return consumption().AttemptID, nil
		}),
		Start: start,
	})
}

func TestOpenCreatesOnlyOverANeverUsedHandoff(t *testing.T) {
	records, attempts := &journalOpenings{}, 0
	m := &memoryStore{}
	s, _ := New(m)
	out, err := open(s, records, &attempts, openStart(handoff.StoreCreate))
	if err != nil || out != nil || records.creates != 1 || records.succeeds != 0 || attempts != 0 || m.calls != 0 {
		t.Fatal("first provisioning", out, err, records.creates, records.succeeds, attempts, m.calls)
	}
	lost := errors.New("journal refused")
	records = &journalOpenings{fail: lost}
	if out, err = open(s, records, &attempts, openStart(handoff.StoreCreate)); out != nil || err != lost || records.creates != 1 || records.succeeds != 0 {
		t.Fatal("failed creation", out, err, records.creates, records.succeeds)
	}

	s, m, _ = terminated(t)
	records = &journalOpenings{}
	calls := m.calls
	if out, err = open(s, records, &attempts, openStart(handoff.StoreCreate)); out != nil || err != domain.ErrHandoffRefused || records.creates != 0 || m.calls != calls {
		t.Fatal("recorded handoff created over", out, err, records.creates)
	}
}

func TestOpenReportsTheStoreAnswerWithoutTouchingTheJournal(t *testing.T) {
	lost := errors.New("handoff load lost")
	for _, mode := range []handoff.StoreMode{handoff.StoreCreate, handoff.StoreOpen} {
		for name, c := range map[string]struct {
			store loadStore
			want  error
		}{
			"error": {loadStore{
				memoryStore: &memoryStore{},
				err:         lost,
			}, lost},
			"nil-head": {loadStore{memoryStore: &memoryStore{}}, domain.ErrHandoffRefused},
		} {
			records, attempts := &journalOpenings{}, 0
			s, _ := New(c.store)
			out, err := open(s, records, &attempts, openStart(mode))
			if out != nil || err != c.want || records.creates+records.succeeds+attempts != 0 || c.store.fenced {
				t.Fatal(mode, name, out, err)
			}
		}
	}
}

func TestOpenRefusesAnUnlistedModeAndANeverUsedSuccessor(t *testing.T) {
	records, attempts := &journalOpenings{}, 0
	m := &memoryStore{}
	s, _ := New(m)
	for _, mode := range []handoff.StoreMode{"", "recover", handoff.StoreOpen} {
		out, err := open(s, records, &attempts, openStart(mode))
		if out != nil || err != domain.ErrHandoffRefused {
			t.Fatal(mode, out, err)
		}
	}
	if records.creates+records.succeeds+attempts+m.calls != 0 {
		t.Fatal("a refused opening acted", records.creates, records.succeeds, attempts, m.calls)
	}
}

func TestOpenConsumesTheTerminatedHandoffBeforeTheJournal(t *testing.T) {
	s, m, _ := terminated(t)
	records, attempts := &journalOpenings{}, 0
	calls := m.calls
	undrained := openStart(handoff.StoreOpen)
	undrained.PreviousHostDrainConfirmed = false
	if out, err := open(s, records, &attempts, undrained); out != nil || err != domain.ErrHandoffRefused || attempts != 0 {
		t.Fatal("undrained successor", out, err, attempts)
	}
	same := openStart(handoff.StoreOpen)
	same.Binding.BackendGeneration = binding().BackendGeneration
	if out, err := open(s, records, &attempts, same); out != nil || err == nil {
		t.Fatal("same generation", out, err)
	}
	lost := errors.New("no entropy")
	blind := identities(func() (string, error) {
		return "", lost
	})
	if out, err := s.Open(context.Background(), OpenParams{
		Opening: records,
		IDs:     blind,
		Start:   openStart(handoff.StoreOpen),
	}); out != nil || err != lost {
		t.Fatal("attempt identity", out, err)
	}
	if records.creates+records.succeeds != 0 || m.calls != calls {
		t.Fatal("a refused successor wrote", records.creates, records.succeeds, m.calls)
	}

	out, err := open(s, records, &attempts, openStart(handoff.StoreOpen))
	if err != nil || records.succeeds != 1 || records.creates != 0 || records.scope != consumption().Next || records.proof == nil {
		t.Fatal("successor", out, err, records.succeeds)
	}
	record := m.head.Record
	if record.Stage != handoff.Consumed || *record.Consumption != consumption() || out == nil || out.anchor.HeadDigest != m.head.Digest {
		t.Fatal("consumption or history lost", record.Stage, out)
	}
}

func TestOpenNeverRetriesAFailedConsumptionOrJournal(t *testing.T) {
	t.Run("publication", func(t *testing.T) {
		s, m, _ := terminated(t)
		m.fault = "error"
		records, attempts := &journalOpenings{}, 0
		if out, err := open(s, records, &attempts, openStart(handoff.StoreOpen)); out != nil || err != domain.ErrHandoffUnknown {
			t.Fatal("lost consumption", out, err)
		}
		if records.succeeds != 0 || !m.fenced {
			t.Fatal("journal opened over an unknown consumption")
		}
	})
	t.Run("journal", func(t *testing.T) {
		s, m, _ := terminated(t)
		lost := errors.New("journal unknown")
		records, attempts := &journalOpenings{fail: lost}, 0
		if out, err := open(s, records, &attempts, openStart(handoff.StoreOpen)); out != nil || err != lost {
			t.Fatal("journal failure", out, err)
		}
		calls := m.calls
		if out, err := open(s, records, &attempts, openStart(handoff.StoreOpen)); out != nil || err != domain.ErrHandoffRefused {
			t.Fatal("consumed handoff reopened", out, err)
		}
		if records.succeeds != 1 || m.calls != calls {
			t.Fatal("journal or consumption repeated", records.succeeds, m.calls)
		}
	})
}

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
	if err = copyOfNext.WithRetirement(context.Background(), func(*journal.RetirementReceipt) error { return nil }); err != domain.ErrHandoffRefused {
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
	if proof, err := consumeOnce(fresh, context.Background(), publication, attempt); !errors.Is(err, domain.ErrHandoffRefused) || proof != nil {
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
		if err != nil || successor == nil || successor.scope != c.Next {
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
		if err := successor.WithRetirement(ctx, func(*journal.RetirementReceipt) error { t.Fatal("replayed proof"); return nil }); err != domain.ErrHandoffRefused {
			t.Fatal("cross-build proof replay", err)
		}
		calls := m.calls
		fresh, _ := New(m)
		if got, err := consumeOnce(fresh, ctx, p, c); got != nil || err != domain.ErrHandoffRefused || m.calls != calls {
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
			if got, err := consumeOnce(fresh, ctx, p, c); got != nil || err != domain.ErrHandoffRefused || m.calls != calls || m.fenced || m.head.Digest != before {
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
			if got, err := consumeOnce(s, ctx, p, c); got != nil || err != domain.ErrHandoffUnknown {
				t.Fatal("unknown cross-build consumption minted proof", err)
			}
			calls := m.calls
			m.fault = ""
			fresh, _ := New(m)
			c.NextBinding.BuildID = "another-build"
			if got, err := consumeOnce(fresh, context.Background(), p, c); got != nil || err != domain.ErrHandoffUnknown || m.calls != calls || !m.fenced {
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
				if err := observe(ctx, s, terminal(*p, [32]byte{1})); !errors.Is(err, domain.ErrHandoffRefused) || m.calls != 1 {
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
				if err := bad.ValidateTransition(m.head.Record, d); !errors.Is(err, domain.ErrHandoffRefused) {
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
			if next, err := consumeOnce(s, ctx, *p, c); next != nil || !errors.Is(err, domain.ErrHandoffRefused) || m.calls != 3 {
				t.Fatal("unsafe successor accepted", err)
			}
		})
	}
}
