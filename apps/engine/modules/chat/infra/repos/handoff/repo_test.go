package handoff

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"

	handoffcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/pkg/profile"
)

// These fixtures contain no filesystem/process proof. They exercise storage
// reply failures, closed decoding and immutable-chain policy only.
type memoryDisk struct {
	records     [][]byte
	fault       string
	fenced      bool
	calls       int
	afterAppend func()
	// staged is the attempt without a commit; released counts its releases.
	staged   *memoryAttempt
	released int
	events   []string
}

func (d *memoryDisk) read(_ context.Context, index int) ([]byte, bool, error) {
	if d.fenced {
		return nil, false, errors.New("unknown fence")
	}
	if d.staged != nil && index == d.staged.index {
		return nil, false, errors.New("attempt without commit")
	}
	if index > len(d.records) {
		return nil, false, nil
	}
	return append([]byte{}, d.records[index-1]...), true, nil
}
func (d *memoryDisk) append(_ context.Context, index int, raw []byte) error {
	d.calls++
	if index != len(d.records)+1 {
		return errors.New("crossed index")
	}
	if d.fault == "partial" {
		d.records = append(d.records, []byte("{"))
		return errors.New("partial publication")
	}
	d.records = append(d.records, append([]byte{}, raw...))
	if d.afterAppend != nil {
		d.afterAppend()
	}
	if d.fault == "lost" {
		return errors.New("lost publication reply")
	}
	return nil
}

type memoryAttempt struct {
	disk  *memoryDisk
	index int
	raw   []byte
}

func (d *memoryDisk) prepare(_ context.Context, index int, raw []byte) (staged, error) {
	d.calls++
	d.events = append(d.events, "prepare")
	if index != len(d.records)+1 {
		return nil, errors.New("crossed index")
	}
	d.staged = &memoryAttempt{
		disk:  d,
		index: index,
		raw:   append([]byte{}, raw...),
	}
	if d.fault == "prepare" {
		return nil, errors.New("attempt not durable")
	}
	return d.staged, nil
}
func (a *memoryAttempt) verify(context.Context) error {
	a.disk.events = append(a.disk.events, "verify")
	if a.disk.fault == "verify" || a.disk.staged != a {
		return errors.New("attempt changed")
	}
	return nil
}
func (a *memoryAttempt) commit(context.Context) error {
	d := a.disk
	d.events = append(d.events, "commit")
	if d.fault == "commit" {
		return errors.New("commit not durable")
	}
	d.staged = nil
	raw := a.raw
	if d.fault == "readback" {
		raw = []byte("{")
	}
	d.records = append(d.records, raw)
	if d.afterAppend != nil {
		d.afterAppend()
	}
	return nil
}
func (a *memoryAttempt) release() error {
	a.disk.released++
	if a.disk.fault == "release" {
		return errors.New("close failed")
	}
	return nil
}

// advance publishes the next stage as its producer does: a Terminated stage is
// prepared and, its reply confirmed, finalized at once.
func advance(ctx context.Context, store *Repo, expected [32]byte, r handoff.Record) (*handoff.Head, error) {
	if r.Stage != handoff.Terminated {
		return store.PublishHandoff(ctx, repoport.HandoffParams{
			PriorDigest: expected,
			Record:      r,
		})
	}
	step, err := store.PrepareHandoff(ctx, repoport.HandoffParams{
		PriorDigest: expected,
		Record:      r,
	})
	if err != nil {
		return nil, err
	}
	return step.Finalize(ctx)
}
func (d *memoryDisk) close() error  { return nil }
func (d *memoryDisk) poison() error { d.fenced = true; return nil }
func recordFixture() handoff.Record {
	b := handoff.Binding{
		ProfileID:         "profile",
		BackendGeneration: "generation-1",
		BuildID:           "build",
		HostLifetimeID:    "host-1",
		ChildLaunchID:     "child-1",
		ParentRoot: journal.Root{
			Device:   1,
			Inode:    2,
			OwnerUID: 501,
		},
		ChatRoot: journal.Root{
			Device:   1,
			Inode:    3,
			OwnerUID: 501,
		},
	}
	receipt := journal.RetirementReceipt{
		Write: journal.RetirementWrite{
			Scope: journal.Scope{
				ProfileID:         b.ProfileID,
				BackendGeneration: b.BackendGeneration,
			},
			Root:     b.ChatRoot,
			Revision: 1,
			Turns:    []journal.RetirementTurn{},
		},
		PublicationDigest: [32]byte{9},
	}
	return handoff.Record{
		Version: 1,
		Stage:   handoff.Captured,
		Origin:  handoff.LiveOwner,
		Publication: handoff.Publication{
			Binding:       b,
			HandoffID:     "handoff-1",
			ReceiptDigest: receipt.PublicationDigest,
		},
		Receipt: receipt,
	}
}

func encode(r handoff.Record) ([]byte, error) {
	return (&holder{}).encode(r)
}

func decode(raw []byte) (handoff.Record, error) {
	return (&holder{}).decode(raw)
}

func repoFixture(d *memoryDisk) *Repo {
	b := recordFixture().Publication.Binding
	return &Repo{owner: &holder{
		roots: Roots{
			ProfileID: b.ProfileID,
			Parent:    Root{Identity: b.ParentRoot},
			Chat:      Root{Identity: b.ChatRoot},
		},
		disk: d,
	}}
}
func nextRecord(t *testing.T, r handoff.Record) handoff.Record {
	t.Helper()
	r = handoff.CopyRecord(r)
	switch r.Stage {
	case handoff.Captured:
		r.Stage = handoff.Acknowledged
		r.ACK = &handoff.ACK{Publication: r.Publication}
	case handoff.Acknowledged:
		raw, err := encode(r)
		d := sha256.Sum256(raw)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		r.Stage = handoff.Terminated
		r.Terminal = &handoff.Terminal{
			Publication:    r.Publication,
			KnownACKDigest: d,
			Kind:           handoff.NormalExit,
			StopMode:       handoff.GracefulStop,
			ExitCode:       &n,
		}
	case handoff.Terminated:
		b := r.Publication.Binding
		b.BackendGeneration = "generation-2"
		b.HostLifetimeID = "host-2"
		b.ChildLaunchID = "child-2"
		r.Stage = handoff.Consumed
		r.Consumption = &handoff.Consumption{
			PreviousHostDrainConfirmed: true,
			Next: journal.Scope{
				ProfileID:         b.ProfileID,
				BackendGeneration: b.BackendGeneration,
			},
			NextBinding: b,
			AttemptID:   "attempt-2",
		}
	default:
		t.Fatal("unexpected fixture stage")
	}
	return r
}

func cancelledRecordFixture() handoff.Record {
	r := recordFixture()
	b := r.Publication.Binding
	fixed := turn.TurnBinding{
		ProfileID:         b.ProfileID,
		BackendGeneration: b.BackendGeneration,
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "task",
		TaskEpoch:         1,
		ParticipantID:     "participant",
		TurnID:            "turn",
		OperationID:       "operation",
		TurnGeneration:    1,
	}
	i := turn.Identity{
		ProfileID:   fixed.ProfileID,
		OwnerID:     fixed.OwnerID,
		SessionID:   fixed.SessionID,
		TaskID:      fixed.TaskID,
		TurnID:      fixed.TurnID,
		OperationID: fixed.OperationID,
		Generation:  fixed.TurnGeneration,
	}
	r.Receipt.Write.PreviousRevision, r.Receipt.Write.Revision = 3, 4
	r.Receipt.Write.Turns = []journal.RetirementTurn{{
		Binding:              fixed,
		AcknowledgedRevision: 3,
		Snapshot: turn.Snapshot{
			Identity:  i,
			Phase:     turn.Cancelled,
			HasResult: true,
			Result: turn.Result{
				ID:      "result",
				Outcome: turn.CancelledOutcome,
				Code:    "NOT_DISPATCHED",
			},
			DeliveryAcknowledged: true,
			LifecycleSettled:     true,
		},
	}}
	return r
}

func repositoryRoundtrip(t *testing.T, r handoff.Record, maximalSuccessor bool) {
	t.Helper()
	ctx := context.Background()
	d := &memoryDisk{}
	store := repoFixture(d)
	b := r.Publication.Binding
	store.owner.roots = Roots{
		ProfileID: b.ProfileID,
		Parent:    Root{Identity: b.ParentRoot},
		Chat:      Root{Identity: b.ChatRoot},
	}
	original := journal.CopyRetirement(r.Receipt.Write)
	head := &handoff.Head{}
	for step := 0; step < 4; step++ {
		previous := head.Digest
		var err error
		head, err = advance(ctx, store, previous, r)
		if err != nil {
			t.Fatal(err)
		}
		// Every stage is decoded in a fresh fixture repository; no live owner is restored.
		fresh := repoFixture(d)
		fresh.owner.roots = store.owner.roots
		loaded, err := fresh.LoadHandoff(ctx)
		if err != nil || loaded.Digest != head.Digest || !journal.SameRetirement(loaded.Record.Receipt.Write, original) {
			t.Fatal("cancelled receipt changed in persisted chain", err)
		}
		if _, err := store.PublishHandoff(ctx, repoport.HandoffParams{
			PriorDigest: previous,
			Record:      r,
		}); !errors.Is(err, Refused) {
			t.Fatal("cancelled transition replayed", err)
		}
		if step < 3 {
			r = nextRecord(t, r)
			if maximalSuccessor && r.Consumption != nil {
				c := r.Consumption
				c.Next.BackendGeneration = strings.Repeat("<", 119) + "n"
				c.NextBinding.BackendGeneration = c.Next.BackendGeneration
				c.NextBinding.HostLifetimeID = strings.Repeat("<", 119) + "h"
				c.NextBinding.ChildLaunchID = strings.Repeat("<", 119) + "c"
				c.AttemptID = strings.Repeat("<", 120)
			}
		}
	}
	if d.calls != 4 || head.Record.Stage != handoff.Consumed {
		t.Fatal("missing single consumption")
	}
}

func publishRetirementHead(t *testing.T, store *Repo, record handoff.Record) *handoff.Head {
	t.Helper()
	ctx := context.Background()
	head, err := store.LoadHandoff(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for step := 0; step < 3; step++ {
		head, err = advance(ctx, store, head.Digest, record)
		if err != nil {
			t.Fatal(err)
		}
		if step < 2 {
			record = nextRecord(t, record)
		}
	}
	return head
}

func nextBuildRecord(t *testing.T, record handoff.Record, generation int, build string) handoff.Record {
	t.Helper()
	r := nextRecord(t, record)
	c := r.Consumption
	c.NextBinding = historyNextBinding(record.Publication.Binding, generation)
	c.NextBinding.BuildID = build
	c.Next.BackendGeneration, c.AttemptID = c.NextBinding.BackendGeneration, fmt.Sprintf("attempt-%d", generation)
	return r
}

func TestRootsOfTakesTheParentFromTheProfileAndTheOwnerFromChat(t *testing.T) {
	roots := RootsOf(profile.Binding{
		ProfileID: "profile",
		Root:      "/p",
		Device:    1,
		Inode:     2,
	},
		profile.Root{
			Path:      "/p/chat",
			ProfileID: "other",
			Device:    3,
			Inode:     4,
			OwnerUID:  501,
		})
	want := Roots{ProfileID: "profile",
		Parent: Root{
			Path: "/p",
			Identity: journal.Root{
				Device:   1,
				Inode:    2,
				OwnerUID: 501,
			},
		},
		Chat: Root{
			Path: "/p/chat",
			Identity: journal.Root{
				Device:   3,
				Inode:    4,
				OwnerUID: 501,
			},
		}}
	if roots != want {
		t.Fatalf("roots %+v", roots)
	}
}

// The helpers below keep each operation's value shape for the cases and hold the
// operation contract: a refusal has no result, anything else has one.

func captured(s *handoffcap.Capability, ctx context.Context, binding handoff.Binding, id string, origin repoport.CleanRetirement) (*handoff.Publication, error) {
	out, err := s.Capture(ctx, capabilityport.CaptureHandoffParams{
		Binding:   binding,
		HandoffID: id,
		Origin:    origin,
	})
	if (out == nil) == (err == nil) {
		panic("capture result disagrees with its refusal")
	}
	return out, err
}

func acked(s *handoffcap.Capability, ctx context.Context, ack handoff.ACK) ([32]byte, error) {
	out, err := s.Acknowledge(ctx, ack)
	if (out == [32]byte{}) == (err == nil) {
		panic("acknowledgement result disagrees with its refusal")
	}
	return out, err
}

// observed records the terminal as the inspection service does, through the
// handoff owner's recorder.
func observed(store repoport.HandoffStore, ctx context.Context, terminal handoff.Terminal) error {
	recorder, err := handoffcap.Recorders{}.Open(store)
	if err != nil {
		return err
	}
	return recorder.ObserveTerminal(ctx, terminal, func(context.Context) error { return nil })
}

// consumption is what one successful open over the handoff leaves its journal.
type consumption struct {
	repoport.CleanRetirement
	scope   journal.Scope
	History *handoffcap.Origin
}

func (c *consumption) Scope() journal.Scope { return c.scope }

func (c *consumption) CreateJournal(context.Context) error { panic("a consumption creates no journal") }

func (c *consumption) SucceedJournal(_ context.Context, p repoport.SucceedJournalParams) error {
	c.scope, c.CleanRetirement = p.Next, p.Origin
	return nil
}

// identities answers the identity a test chooses.
type identities func() (string, error)

func (i identities) NewID() (string, error) {
	return i()
}

// consumeOnce opens the successor of the terminated handoff.
func consumeOnce(s *handoffcap.Capability, ctx context.Context, next handoff.Consumption) (*consumption, error) {
	out := &consumption{}
	opened, err := s.Open(ctx, handoffcap.OpenParams{
		Opening: out,
		IDs: identities(func() (string, error) {
			return next.AttemptID, nil
		}),
		Start: handoff.Start{
			Mode:                       handoff.StoreOpen,
			Binding:                    next.NextBinding,
			PreviousHostDrainConfirmed: next.PreviousHostDrainConfirmed,
		},
	})
	if (opened == nil) == (err == nil) {
		panic("consumption result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	out.History = opened
	return out, nil
}

// retired returns the original proof only on success.
func retired(s *lifecyclecap.Capability, ctx context.Context) (repoport.CleanRetirement, error) {
	out, err := s.Retire(ctx)
	if (out == nil) == (err == nil) {
		panic("retirement result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}
