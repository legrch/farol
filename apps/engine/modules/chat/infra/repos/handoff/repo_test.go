package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	policy "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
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
	d.staged = &memoryAttempt{disk: d, index: index, raw: append([]byte{}, raw...)}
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
func advance(ctx context.Context, repo *Repository, expected [32]byte, r handoff.Record) (*handoff.Head, error) {
	if r.Stage != handoff.Terminated {
		return repo.Publish(ctx, expected, r)
	}
	step, err := repo.Prepare(ctx, expected, r)
	if err != nil {
		return nil, err
	}
	return step.Finalize(ctx)
}
func (d *memoryDisk) close() error  { return nil }
func (d *memoryDisk) poison() error { d.fenced = true; return nil }
func recordFixture() handoff.Record {
	b := handoff.Binding{ProfileID: "profile", BackendGeneration: "generation-1", BuildID: "build", HostLifetimeID: "host-1", ChildLaunchID: "child-1", ParentRoot: journal.Root{Device: 1, Inode: 2, OwnerUID: 501}, ChatRoot: journal.Root{Device: 1, Inode: 3, OwnerUID: 501}}
	receipt := journal.RetirementReceipt{Write: journal.RetirementWrite{Scope: journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}, Root: b.ChatRoot, Revision: 1, Turns: []journal.RetirementTurn{}}, PublicationDigest: [32]byte{9}}
	return handoff.Record{Version: 1, Stage: handoff.Captured, Origin: handoff.LiveOwner, Publication: handoff.Publication{Binding: b, HandoffID: "handoff-1", ReceiptDigest: receipt.PublicationDigest}, Receipt: receipt}
}

func encode(r handoff.Record) ([]byte, error) {
	return (&owner{}).encode(r)
}

func decode(raw []byte) (handoff.Record, error) {
	return (&owner{}).decode(raw)
}

func repoFixture(d *memoryDisk) *Repository {
	b := recordFixture().Publication.Binding
	return &Repository{owner: &owner{roots: Roots{ProfileID: b.ProfileID, Parent: Root{Identity: b.ParentRoot}, Chat: Root{Identity: b.ChatRoot}}, disk: d}}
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
		r.Terminal = &handoff.Terminal{Publication: r.Publication, KnownACKDigest: d, Kind: handoff.NormalExit, StopMode: handoff.GracefulStop, ExitCode: &n}
	case handoff.Terminated:
		b := r.Publication.Binding
		b.BackendGeneration = "generation-2"
		b.HostLifetimeID = "host-2"
		b.ChildLaunchID = "child-2"
		r.Stage = handoff.Consumed
		r.Consumption = &handoff.Consumption{PreviousHostDrainConfirmed: true, Next: journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}, NextBinding: b, AttemptID: "attempt-2"}
	default:
		t.Fatal("unexpected fixture stage")
	}
	return r
}
func TestRepositoryComparePublishAndReplay(t *testing.T) {
	ctx := context.Background()
	d := &memoryDisk{}
	repo := repoFixture(d)
	r := recordFixture()
	head, err := repo.Load(ctx)
	if err != nil || head.Record != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		prior := head.Digest
		head, err = advance(ctx, repo, prior, r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = repo.Publish(ctx, prior, r); !errors.Is(err, Refused) {
			t.Fatal("replayed transition", err)
		}
		if i < 3 {
			r = nextRecord(t, r)
		}
	}
	if d.calls != 4 {
		t.Fatal("refused replay wrote bytes")
	}
	reopened := repoFixture(d)
	loaded, err := reopened.Load(ctx)
	if err != nil || loaded.Digest != head.Digest || loaded.Record.Stage != handoff.Consumed {
		t.Fatal("consumed fence lost", err)
	}
}

func cancelledRecordFixture() handoff.Record {
	r := recordFixture()
	b := r.Publication.Binding
	fixed := turn.TurnBinding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 1}
	i := turn.Identity{ProfileID: fixed.ProfileID, OwnerID: fixed.OwnerID, SessionID: fixed.SessionID, TaskID: fixed.TaskID, TurnID: fixed.TurnID, OperationID: fixed.OperationID, Generation: fixed.TurnGeneration}
	r.Receipt.Write.PreviousRevision, r.Receipt.Write.Revision = 3, 4
	r.Receipt.Write.Turns = []journal.RetirementTurn{{Binding: fixed, AcknowledgedRevision: 3, Snapshot: turn.Snapshot{Identity: i, Phase: turn.Cancelled, HasResult: true, Result: turn.Result{ID: "result", Outcome: turn.CancelledOutcome, Code: "NOT_DISPATCHED"}, DeliveryAcknowledged: true, LifecycleSettled: true}}}
	return r
}

// Memory storage qualifies the persisted codec/chain, not native files or exit.
func TestRepositoryNeverDispatchedRoundtripAndReplay(t *testing.T) {
	for _, count := range []int{1, 8} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			r := cancelledRecordFixture()
			seed := r.Receipt.Write.Turns[0]
			r.Receipt.Write.Turns = nil
			for index := 0; index < count; index++ {
				v := seed
				v.Binding.OperationID = fmt.Sprintf("operation-%04d", index)
				v.Binding.TurnID = fmt.Sprintf("turn-%04d", index)
				v.Snapshot.Identity.OperationID = v.Binding.OperationID
				v.Snapshot.Identity.TurnID = v.Binding.TurnID
				v.AcknowledgedRevision = uint64(3 * (index + 1))
				r.Receipt.Write.Turns = append(r.Receipt.Write.Turns, v)
			}
			r.Receipt.Write.PreviousRevision = uint64(3 * count)
			r.Receipt.Write.Revision = r.Receipt.Write.PreviousRevision + 1
			repositoryRoundtrip(t, r, false)
		})
	}
}

func repositoryRoundtrip(t *testing.T, r handoff.Record, maximalSuccessor bool) {
	t.Helper()
	ctx := context.Background()
	d := &memoryDisk{}
	repo := repoFixture(d)
	b := r.Publication.Binding
	repo.owner.roots = Roots{ProfileID: b.ProfileID, Parent: Root{Identity: b.ParentRoot}, Chat: Root{Identity: b.ChatRoot}}
	original := journal.CopyRetirement(r.Receipt.Write)
	head := &handoff.Head{}
	for step := 0; step < 4; step++ {
		previous := head.Digest
		var err error
		head, err = advance(ctx, repo, previous, r)
		if err != nil {
			t.Fatal(err)
		}
		// Every stage is decoded in a fresh fixture repository; no live owner is restored.
		fresh := repoFixture(d)
		fresh.owner.roots = repo.owner.roots
		loaded, err := fresh.Load(ctx)
		if err != nil || loaded.Digest != head.Digest || !journal.SameRetirement(loaded.Record.Receipt.Write, original) {
			t.Fatal("cancelled receipt changed in persisted chain", err)
		}
		if _, err := repo.Publish(ctx, previous, r); !errors.Is(err, Refused) {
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

// Max-length HTML-escaped IDs and numeric/digest bounds exercise late-stage
// metadata growth independently of the unchanged retirement payload. The
// terminal/drain remain explicit fixtures; this is no host/process witness.
func TestRepositoryRetirementBudgetReservesEveryLaterStage(t *testing.T) {
	r := cancelledRecordFixture()
	id := strings.Repeat("<", 120)
	b := &r.Publication.Binding
	b.ProfileID, b.BackendGeneration, b.BuildID, b.HostLifetimeID, b.ChildLaunchID = id, id, id, id, id
	b.ParentRoot = journal.Root{Device: math.MaxUint64, Inode: math.MaxUint64 - 1, OwnerUID: math.MaxUint32}
	b.ChatRoot = journal.Root{Device: math.MaxUint64, Inode: math.MaxUint64, OwnerUID: math.MaxUint32}
	r.Publication.HandoffID = id
	for index := range r.Publication.ReceiptDigest {
		r.Publication.ReceiptDigest[index] = 255
	}
	r.Receipt.PublicationDigest = r.Publication.ReceiptDigest
	w := &r.Receipt.Write
	w.Scope = journal.Scope{ProfileID: id, BackendGeneration: id}
	w.Root = b.ChatRoot
	w.PreviousRevision, w.Revision = math.MaxUint64-2, math.MaxUint64-1
	seed := w.Turns[0]
	seed.Binding = turn.TurnBinding{ProfileID: id, BackendGeneration: id, OwnerID: id, SessionID: id, TaskID: id, TaskEpoch: math.MaxUint64, ParticipantID: id, TurnID: id, OperationID: id, TurnGeneration: math.MaxUint64}
	seed.Snapshot.Identity = turn.Identity{ProfileID: id, OwnerID: id, SessionID: id, TaskID: id, TurnID: id, OperationID: id, Generation: math.MaxUint64}
	seed.Snapshot.Result.ID = id
	w.Turns = nil
	var oversized handoff.Record
	for index := 0; index < turn.MaxRequests; index++ {
		v := seed
		unique := strings.Repeat("<", 116) + fmt.Sprintf("%04d", index)
		v.Binding.OperationID, v.Binding.TurnID = unique, unique
		v.Snapshot.Identity.OperationID, v.Snapshot.Identity.TurnID = unique, unique
		v.AcknowledgedRevision = math.MaxUint64 - 2 - uint64(index)
		w.Turns = append(w.Turns, v)
		raw, err := json.Marshal(*w)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) > 1024*1024 {
			oversized = handoff.CopyRecord(r)
			w.Turns = w.Turns[:len(w.Turns)-1]
			break
		}
	}
	if oversized.Receipt.Write.Turns == nil {
		t.Fatal("fixture never reached retirement budget")
	}
	raw, err := json.Marshal(*w)
	if err != nil || len(raw) < 1024*1024-16384 {
		t.Fatal("fixture is not near retirement budget", len(raw), err)
	}
	repositoryRoundtrip(t, r, true)
	d := &memoryDisk{}
	repo := repoFixture(d)
	repo.owner.roots = Roots{ProfileID: b.ProfileID, Parent: Root{Identity: b.ParentRoot}, Chat: Root{Identity: b.ChatRoot}}
	if _, err := repo.Digest(oversized); !errors.Is(err, Invalid) {
		t.Fatal("oversize digest admitted", err)
	}
	if h, err := repo.Publish(context.Background(), [32]byte{}, oversized); h != nil || !errors.Is(err, Invalid) || d.calls != 0 {
		t.Fatal("oversize retirement published", err, d.calls)
	}
}

func TestCodecNeverDispatchedRejectsUnsafePersistedProjection(t *testing.T) {
	r := cancelledRecordFixture()
	// Marshal bypasses encode's pre-publication policy to exercise decode itself.
	r.Receipt.Write.Turns[0].Snapshot.SendIntent = true
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decode(raw); err == nil {
		t.Fatal("unsafe persisted cancellation decoded")
	}
	d := &memoryDisk{records: [][]byte{raw}}
	if head, err := repoFixture(d).Load(context.Background()); head != nil || !errors.Is(err, Unknown) {
		t.Fatal("unsafe persisted cancellation minted known head", err)
	}
	if d.calls != 0 {
		t.Fatal("bad stored receipt was repaired")
	}
}
func TestRepositoryPublicationFailureFencesReopen(t *testing.T) {
	for _, fault := range []string{"partial", "lost"} {
		t.Run(fault, func(t *testing.T) {
			d := &memoryDisk{fault: fault}
			repo := repoFixture(d)
			if h, err := repo.Publish(context.Background(), [32]byte{}, recordFixture()); !errors.Is(err, Unknown) || h != nil {
				t.Fatal("unknown minted receipt", err)
			}
			if _, err := repo.Load(context.Background()); !errors.Is(err, Unknown) {
				t.Fatal("sticky failure lost", err)
			}
			if _, err := repoFixture(d).Load(context.Background()); !errors.Is(err, Unknown) {
				t.Fatal("unknown reopened", err)
			}
			if d.calls != 1 {
				t.Fatal("publication retried")
			}
		})
	}
}
func TestRepositoryRefusesCrossRootsAndBadChain(t *testing.T) {
	for _, name := range []string{"profile", "parent", "chat", "ACK-first", "missing-ACK", "malformed"} {
		t.Run(name, func(t *testing.T) {
			r := recordFixture()
			switch name {
			case "profile":
				r.Publication.Binding.ProfileID = "other"
				r.Receipt.Write.Scope.ProfileID = "other"
			case "parent":
				r.Publication.Binding.ParentRoot.Inode++
			case "chat":
				r.Publication.Binding.ChatRoot.Inode++
				r.Receipt.Write.Root.Inode++
			case "ACK-first":
				r = nextRecord(t, r)
			case "missing-ACK":
				r = nextRecord(t, nextRecord(t, r))
				r.ACK = nil
			}
			raw, err := encode(r)
			if name == "malformed" {
				raw = []byte("{")
			} else if err != nil {
				raw = []byte("null")
			}
			d := &memoryDisk{records: [][]byte{raw}}
			if h, err := repoFixture(d).Load(context.Background()); !errors.Is(err, Unknown) || h != nil {
				t.Fatal("bad persisted record accepted", err)
			}
		})
	}
}
func TestCodecRejectsNoncanonicalAndClosedUnknown(t *testing.T) {
	raw, err := encode(recordFixture())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{nil, []byte("null"), append(append([]byte{}, raw...), byte(' ')), append(append([]byte{}, raw...), raw...), append([]byte(`{"Version":1,`), raw[1:]...), append([]byte(`{"Unknown":true,`), raw[1:]...), []byte(`{"Version":99}`), make([]byte, maxBytes+1), []byte{255}} {
		if _, err := decode(bad); err == nil {
			t.Fatal("noncanonical bytes accepted")
		}
	}
	got, err := decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	canonical, _ := encode(got)
	digest := sha256.Sum256(canonical)
	if digest != sha256.Sum256(raw) {
		t.Fatal("canonical head mismatch")
	}
}
func TestRepositoryRejectsHistoricalGenerationAndAttemptReuse(t *testing.T) {
	r := recordFixture()
	history := []handoff.Record{}
	for i := 0; i < 4; i++ {
		history = append(history, r)
		if i < 3 {
			r = nextRecord(t, r)
		}
	}
	n := recordFixture()
	n.Publication.Binding = r.Consumption.NextBinding
	n.Receipt.Write.Scope = r.Consumption.Next
	n.Publication.HandoffID = "handoff-2"
	if reused(history, n) {
		t.Fatal("fresh actual generation refused")
	}
	bad := handoff.CopyRecord(n)
	bad.Publication.HandoffID = "handoff-1"
	if !reused(history, bad) {
		t.Fatal("old handoff ID reused")
	}
	consumed := nextRecord(t, nextRecord(t, nextRecord(t, n)))
	consumed.Consumption.Next.BackendGeneration = "generation-1"
	consumed.Consumption.NextBinding.BackendGeneration = "generation-1"
	if !reused(history, consumed) {
		t.Fatal("old origin generation reused")
	}
}

func TestRepositoryRefusesHistoricalHostAndChildBeforeSuccessor(t *testing.T) {
	for _, identity := range []string{"host", "child"} {
		t.Run(identity, func(t *testing.T) {
			ctx := context.Background()
			disk := &memoryDisk{}
			repo := repoFixture(disk)
			var head *handoff.Head
			var err error
			r := recordFixture()
			head, _ = repo.Load(ctx)
			for step := 0; step < 4; step++ {
				head, err = advance(ctx, repo, head.Digest, r)
				if err != nil {
					t.Fatal(err)
				}
				if step < 3 {
					r = nextRecord(t, r)
				}
			}
			successor := r.Consumption
			r = recordFixture()
			r.Publication.Binding = successor.NextBinding
			r.Publication.HandoffID = "handoff-2"
			r.Receipt.Write.Scope = successor.Next
			for step := 0; step < 3; step++ {
				head, err = advance(ctx, repo, head.Digest, r)
				if err != nil {
					t.Fatal(err)
				}
				r = nextRecord(t, r)
			}
			r.Consumption.Next.BackendGeneration = "generation-3"
			r.Consumption.NextBinding.BackendGeneration = "generation-3"
			r.Consumption.NextBinding.HostLifetimeID = "host-3"
			r.Consumption.NextBinding.ChildLaunchID = "child-3"
			r.Consumption.AttemptID = "attempt-3"
			if identity == "host" {
				r.Consumption.NextBinding.HostLifetimeID = "host-1"
			} else {
				r.Consumption.NextBinding.ChildLaunchID = "child-1"
			}
			// Adjacent identities are distinct; the bounded historical chain must veto.
			if err := r.Validate(); err != nil {
				t.Fatal(err)
			}
			if got, err := repo.Publish(ctx, head.Digest, r); got != nil || !errors.Is(err, Refused) {
				t.Fatal("historical identity minted successor", err)
			}
			if disk.calls != 7 {
				t.Fatal("refused consumption appended", disk.calls)
			}
		})
	}
}

func publishRetirementHead(t *testing.T, repo *Repository, record handoff.Record) *handoff.Head {
	t.Helper()
	ctx := context.Background()
	head, err := repo.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for step := 0; step < 3; step++ {
		head, err = advance(ctx, repo, head.Digest, record)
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

func TestRepositoryCrossBuildEmptyChainReopenAndCAS(t *testing.T) {
	ctx := context.Background()
	d := &memoryDisk{}
	repo := repoFixture(d)
	r := recordFixture()
	for cycle := 1; cycle <= 2; cycle++ {
		head := publishRetirementHead(t, repo, r)
		if !head.EmptyRetirementChain {
			t.Fatal("empty prefix was not qualified")
		}
		before, calls := head.Digest, d.calls
		head.EmptyRetirementChain = false
		repo = repoFixture(d)
		head, err := repo.Load(ctx)
		if err != nil || !head.EmptyRetirementChain || head.Digest != before {
			t.Fatal("derived fact was lost or caller mutation escaped", err)
		}
		next := nextBuildRecord(t, *head.Record, cycle+1, fmt.Sprintf("build-%d", cycle+1))
		if got, err := repo.Publish(ctx, [32]byte{55}, next); got != nil || !errors.Is(err, Refused) || d.calls != calls || d.fenced {
			t.Fatal("cross-build stale CAS appended or fenced", err)
		}
		published, err := repo.Publish(ctx, before, next)
		if err != nil || !published.EmptyRetirementChain || published.Record.Publication != r.Publication || published.Record.Consumption.NextBinding != next.Consumption.NextBinding {
			t.Fatal("cross-build publication changed build provenance", err)
		}
		loaded, err := repoFixture(d).Load(ctx)
		if err != nil || loaded.Digest != published.Digest || !loaded.EmptyRetirementChain {
			t.Fatal("cross-build chain did not reopen", err)
		}
		r = historyRecord(next.Consumption.NextBinding, fmt.Sprintf("handoff-%d", cycle+1))
	}
	for _, raw := range d.records {
		if strings.Contains(string(raw), "EmptyRetirementChain") {
			t.Fatal("derived head fact changed persisted format")
		}
	}
}

func TestRepositoryCrossBuildRefusesNonemptyAncestorBeforeAppendAndOnRead(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancelled-%t", cancelled), func(t *testing.T) {
			ctx := context.Background()
			d := &memoryDisk{}
			original := historyRecord(recordFixture().Publication.Binding, "handoff-1", historyTurnSpec{"operation", "owner", cancelled})
			anchor := historyCycle(t, d, original, historyNextBinding(original.Publication.Binding, 2))
			repo := repoFixture(d)
			head := publishRetirementHead(t, repo, historyRecord(anchor.Consumption.NextBinding, "handoff-2"))
			if head.EmptyRetirementChain || len(head.Record.Receipt.Write.Turns) != 0 {
				t.Fatal("latest empty retirement hid ancestor")
			}
			next := nextBuildRecord(t, *head.Record, 3, "new-build")
			calls, count, digest := d.calls, len(d.records), head.Digest
			service, _ := policy.New(repo)
			if got, err := consumeOnce(service, ctx, *next.Consumption); got != nil || !errors.Is(err, policy.Refused) || d.calls != calls || d.fenced {
				t.Fatal("nonempty ancestor reached consume publication", err)
			}
			// Direct append has to enforce the same rule without the service.
			if got, err := repo.Publish(ctx, digest, next); got != nil || !errors.Is(err, Refused) || d.calls != calls || len(d.records) != count || d.fenced {
				t.Fatal("direct append bypassed ancestor refusal", err)
			}
			if got, err := repo.Load(ctx); err != nil || got.Digest != digest || got.EmptyRetirementChain {
				t.Fatal("known refusal changed retained head", err)
			}
			// A canonical individually valid record is not a valid retained chain.
			raw, err := encode(next)
			if err != nil {
				t.Fatal("record alone should be structurally valid", err)
			}
			d.records = append(d.records, raw)
			if got, err := repoFixture(d).Load(ctx); got != nil || !errors.Is(err, Unknown) || !d.fenced || d.calls != calls {
				t.Fatal("read accepted an incompatible persisted edge", err)
			}
		})
	}
}

func TestRepositoryCrossBuildPublicationUnknownStaysFenced(t *testing.T) {
	for _, fault := range []string{"partial", "lost", "late"} {
		t.Run(fault, func(t *testing.T) {
			d := &memoryDisk{}
			repo := repoFixture(d)
			head := publishRetirementHead(t, repo, recordFixture())
			next := nextBuildRecord(t, *head.Record, 2, "new-build")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d.fault = fault
			if fault == "late" {
				d.afterAppend = cancel
			}
			if got, err := repo.Publish(ctx, head.Digest, next); got != nil || !errors.Is(err, Unknown) || !d.fenced {
				t.Fatal("uncertain cross-build publication admitted", err)
			}
			calls := d.calls
			d.fault, d.afterAppend = "", nil
			fresh := repoFixture(d)
			if got, err := fresh.Load(context.Background()); got != nil || !errors.Is(err, Unknown) {
				t.Fatal("new repository forgot unknown", err)
			}
			next.Consumption.NextBinding.BuildID = "another-build"
			if got, err := fresh.Publish(context.Background(), head.Digest, next); got != nil || !errors.Is(err, Unknown) || d.calls != calls {
				t.Fatal("new build retried unknown publication", err)
			}
		})
	}
}

// memoryTerminal publishes Captured and Acknowledged and returns the
// Terminated record that may follow them.
func memoryTerminal(t *testing.T, repo *Repository) (*handoff.Head, handoff.Record) {
	t.Helper()
	ctx := context.Background()
	r := recordFixture()
	head, err := repo.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for step := 0; step < 2; step++ {
		if head, err = repo.Publish(ctx, head.Digest, r); err != nil {
			t.Fatal(err)
		}
		r = nextRecord(t, r)
	}
	return head, r
}

// Publish never completes a Terminated stage; Prepare takes only that stage,
// over the exact head.
func TestRepositoryTerminatedStageIsOnlyPrepared(t *testing.T) {
	ctx := context.Background()
	d := &memoryDisk{}
	repo := repoFixture(d)
	head, terminated := memoryTerminal(t, repo)
	if got, err := repo.Publish(ctx, head.Digest, terminated); got != nil || !errors.Is(err, Refused) {
		t.Fatal("a terminal was published complete", err)
	}
	if got, err := repo.Prepare(ctx, head.Digest, *head.Record); got != nil || !errors.Is(err, Invalid) {
		t.Fatal("another stage was prepared", err)
	}
	if got, err := repo.Prepare(ctx, [32]byte{5}, terminated); got != nil || !errors.Is(err, Refused) {
		t.Fatal("a terminal was prepared over another head", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := repo.Prepare(cancelled, head.Digest, terminated); got != nil || !errors.Is(err, Cancelled) {
		t.Fatal("a cancelled preparation ran", err)
	}
	if d.calls != 2 || len(d.records) != 2 || d.fenced {
		t.Fatal("a refusal wrote or fenced", d.calls, len(d.records), d.fenced)
	}
}

// Prepare writes only the attempt. Finalize verifies it, then writes its
// commit, once; the finalized stage is consumable.
func TestRepositoryFinalizeCompletesThePreparedStage(t *testing.T) {
	ctx := context.Background()
	d := &memoryDisk{}
	repo := repoFixture(d)
	head, terminated := memoryTerminal(t, repo)
	step, err := repo.Prepare(ctx, head.Digest, terminated)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(d.events, ",") != "prepare" || len(d.records) != 2 || d.released != 0 {
		t.Fatal("preparation completed the stage", d.events, len(d.records))
	}
	done, err := step.Finalize(ctx)
	if err != nil || done.Record.Stage != handoff.Terminated || !done.EmptyRetirementChain {
		t.Fatal("the prepared stage was not completed", err)
	}
	if strings.Join(d.events, ",") != "prepare,verify,commit" || d.released != 1 {
		t.Fatal("the commit was not after the verification", d.events, d.released)
	}
	loaded, err := repo.Load(ctx)
	if err != nil || loaded.Digest != done.Digest {
		t.Fatal("the completed head differs from the stored one", err)
	}
	if got, err := step.Finalize(ctx); got != nil || !errors.Is(err, Invalid) {
		t.Fatal("finalized twice", err)
	}
	if err := step.Abandon(ctx); !errors.Is(err, Invalid) || d.fenced || d.released != 1 {
		t.Fatal("a completed stage was abandoned", err, d.fenced)
	}
	if _, err := repo.Publish(ctx, done.Digest, nextRecord(t, terminated)); err != nil {
		t.Fatal("the finalized terminal was not consumable", err)
	}
}

// A preparation or completion that fails in any way is UNKNOWN, fences, writes
// no commit beyond the failed one, releases the attempt once and is not retried.
func TestRepositoryUnfinishedTerminalStaysUnknown(t *testing.T) {
	for _, fault := range []string{"prepare", "verify", "commit", "readback", "release", "cancelled", "late", "prefix-changed", "prefix-gone", "loaded", "published"} {
		t.Run(fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d := &memoryDisk{}
			repo := repoFixture(d)
			head, terminated := memoryTerminal(t, repo)
			if fault == "prepare" {
				d.fault = fault
				if step, err := repo.Prepare(ctx, head.Digest, terminated); step != nil || !errors.Is(err, Unknown) || !d.fenced {
					t.Fatal("a failed preparation was not unknown", err)
				}
				return
			}
			step, err := repo.Prepare(ctx, head.Digest, terminated)
			if err != nil {
				t.Fatal(err)
			}
			switch fault {
			case "verify", "commit", "readback", "release":
				d.fault = fault
			case "cancelled":
				cancel()
			case "late":
				d.afterAppend = cancel
			case "prefix-changed":
				d.records[1] = d.records[0]
			case "prefix-gone":
				d.records = d.records[:1]
			case "loaded":
				if got, err := repo.Load(ctx); got != nil || !errors.Is(err, Unknown) {
					t.Fatal("a provisional stage was readable", err)
				}
			case "published":
				if got, err := repo.Publish(ctx, head.Digest, terminated); got != nil || !errors.Is(err, Unknown) {
					t.Fatal("a stage passed the provisional one", err)
				}
			}
			records := len(d.records)
			if got, err := step.Finalize(ctx); got != nil || !errors.Is(err, Unknown) || !d.fenced {
				t.Fatal("an unfinished terminal was not unknown and fenced", err, d.fenced)
			}
			// Only a fault at or after the commit can leave a record behind.
			if fault != "readback" && fault != "release" && fault != "late" && len(d.records) != records {
				t.Fatal("a commit was written", records, len(d.records))
			}
			_ = repo.Close()
			if d.released != 1 {
				t.Fatal("the attempt was not released once", d.released)
			}
			if got, err := step.Finalize(context.Background()); got != nil || !errors.Is(err, Unknown) {
				t.Fatal("an unfinished terminal was retried", err)
			}
		})
	}
}

// A valid change of an older cycle leaves the current cycle's digests as they
// were. Finalize still refuses it: the prefix is not the one it prepared on.
func TestRepositoryFinalizeRefusesARewrittenOlderCycle(t *testing.T) {
	ctx := context.Background()
	d := &memoryDisk{}
	repo := repoFixture(d)
	head, err := repo.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := recordFixture()
	for step := 0; step < 4; step++ {
		if head, err = advance(ctx, repo, head.Digest, r); err != nil {
			t.Fatal(step, err)
		}
		if step < 3 {
			r = nextRecord(t, r)
		}
	}
	consumed := r
	r = recordFixture()
	r.Publication.Binding = consumed.Consumption.NextBinding
	r.Publication.HandoffID = "handoff-2"
	r.Receipt.Write.Scope = consumed.Consumption.Next
	for step := 0; step < 2; step++ {
		if head, err = repo.Publish(ctx, head.Digest, r); err != nil {
			t.Fatal(step, err)
		}
		r = nextRecord(t, r)
	}
	step, err := repo.Prepare(ctx, head.Digest, r)
	if err != nil {
		t.Fatal(err)
	}
	consumed.Consumption.AttemptID = "attempt-other"
	raw, err := encode(consumed)
	if err != nil {
		t.Fatal(err)
	}
	d.records[3] = raw
	if got, err := step.Finalize(ctx); got != nil || !errors.Is(err, Unknown) || !d.fenced || len(d.records) != 6 {
		t.Fatal("a terminal was completed over another prefix", err, d.fenced, len(d.records))
	}
}

// Abandon writes no commit and fences; Close releases an unsettled step without
// completing it, and reports a release it could not make.
func TestRepositoryAbandonAndCloseNeverComplete(t *testing.T) {
	for _, c := range []string{"abandon", "close", "close-fails"} {
		t.Run(c, func(t *testing.T) {
			ctx := context.Background()
			d := &memoryDisk{}
			repo := repoFixture(d)
			head, terminated := memoryTerminal(t, repo)
			step, err := repo.Prepare(ctx, head.Digest, terminated)
			if err != nil {
				t.Fatal(err)
			}
			switch c {
			case "abandon":
				if err := step.Abandon(ctx); err != nil || !d.fenced || d.released != 1 {
					t.Fatal("abandonment did not fence and release", err, d.fenced, d.released)
				}
				if err := repo.Close(); err != nil {
					t.Fatal(err)
				}
			case "close":
				if err := repo.Close(); err != nil {
					t.Fatal(err)
				}
				if err := step.Abandon(ctx); !errors.Is(err, Unknown) {
					t.Fatal("abandoned after close", err)
				}
			case "close-fails":
				d.fault = "release"
				if err := repo.Close(); !errors.Is(err, Unknown) {
					t.Fatal("a failed release was not reported", err)
				}
			}
			if got, err := step.Finalize(ctx); got != nil || !errors.Is(err, Unknown) || len(d.records) != 2 || d.released != 1 {
				t.Fatal("an unsettled step was completed", err, len(d.records), d.released)
			}
		})
	}
}

func TestRootsOfTakesTheParentFromTheProfileAndTheOwnerFromChat(t *testing.T) {
	roots := RootsOf(profile.Binding{ProfileID: "profile", Root: "/p", Device: 1, Inode: 2},
		profile.Root{Path: "/p/chat", ProfileID: "other", Device: 3, Inode: 4, OwnerUID: 501})
	want := Roots{ProfileID: "profile",
		Parent: Root{Path: "/p", Identity: journal.Root{Device: 1, Inode: 2, OwnerUID: 501}},
		Chat:   Root{Path: "/p/chat", Identity: journal.Root{Device: 3, Inode: 4, OwnerUID: 501}}}
	if roots != want {
		t.Fatalf("roots %+v", roots)
	}
}

// The helpers below keep each operation's value shape for the cases and hold the
// operation contract: a refusal has no result, anything else has one.

func captured(s *policy.Service, ctx context.Context, binding handoff.Binding, id string, origin repoport.CleanRetirement) (*handoff.Publication, error) {
	retirement := policy.NewRetirement(policy.RetirementDependencies{Gate: &sync.Mutex{}, Owner: s, Binding: binding,
		Freeze: func(context.Context) (repoport.CleanRetirement, error) { return origin, nil }})
	out, err := retirement.Prepare(ctx, policy.PrepareCommand{HandoffID: id})
	if (out == nil) == (err == nil) {
		panic("capture result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	return &out.Publication, nil
}

func acked(s *policy.Service, ctx context.Context, ack handoff.ACK) ([32]byte, error) {
	out, err := s.Acknowledge(ctx, policy.AcknowledgeCommand{ACK: ack})
	if (out == nil) == (err == nil) {
		panic("acknowledgement result disagrees with its refusal")
	}
	if err != nil {
		return [32]byte{}, err
	}
	return out.Digest, nil
}

// observed records the terminal as the inspection service does, through the
// handoff owner's recorder.
func observed(store repoport.HandoffStore, ctx context.Context, terminal handoff.Terminal) error {
	recorder, err := policy.Recorder{}.Open(store)
	if err != nil {
		return err
	}
	return recorder.ObserveTerminal(ctx, terminal, func(context.Context) error { return nil })
}

// consumption is what one successful open over the handoff leaves its journal.
type consumption struct {
	repoport.CleanRetirement
	scope   journal.Scope
	History *policy.HistoryOrigin
}

func (c *consumption) Scope() journal.Scope { return c.scope }

func (c *consumption) Create(context.Context) error { panic("a consumption creates no journal") }

func (c *consumption) Succeed(_ context.Context, scope journal.Scope, proof repoport.CleanRetirement) error {
	c.scope, c.CleanRetirement = scope, proof
	return nil
}

// consumeOnce opens the successor of the terminated handoff.
func consumeOnce(s *policy.Service, ctx context.Context, next handoff.Consumption) (*consumption, error) {
	out := &consumption{}
	opened, err := policy.OpenWith(s, out, func() (string, error) { return next.AttemptID, nil }).Open(ctx,
		policy.OpenCommand{Mode: handoff.StoreOpen, Binding: next.NextBinding, PreviousHostDrainConfirmed: next.PreviousHostDrainConfirmed})
	if (opened == nil) == (err == nil) {
		panic("consumption result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	out.History = opened.History
	return out, nil
}

// retired returns the original proof only on success.
func retired(s *lifecycle.Service, ctx context.Context) (repoport.CleanRetirement, error) {
	out, err := lifecycle.Retire(ctx, s)
	if (out == nil) == (err == nil) {
		panic("retirement result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// The stored record of each stage: ACK, terminal and consumption appear as null
// until reached, and a retained turn keeps every witness.
func TestHandoffRecordGoldenBytes(t *testing.T) {
	const captured, consumed = `{"Version":1,"Stage":"ORIGIN_CAPTURED","Origin":"LIVE_OWNER_CALLBACK","Publication":{"Binding":{"ProfileID":"profile","BackendGeneration":"generation-1","BuildID":"build","HostLifetimeID":"host-1","ChildLaunchID":"child-1","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":3,"OwnerUID":501}},"HandoffID":"handoff-1","ReceiptDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"Receipt":{"Write":{"Scope":{"ProfileID":"profile","BackendGeneration":"generation-1"},"Root":{"Device":1,"Inode":3,"OwnerUID":501},"PreviousRevision":0,"Revision":1,"Turns":[]},"PublicationDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"ACK":null,"Terminal":null,"Consumption":null}`, `{"Version":1,"Stage":"SUCCESSOR_CONSUMED","Origin":"LIVE_OWNER_CALLBACK","Publication":{"Binding":{"ProfileID":"profile","BackendGeneration":"generation-1","BuildID":"build","HostLifetimeID":"host-1","ChildLaunchID":"child-1","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":3,"OwnerUID":501}},"HandoffID":"handoff-1","ReceiptDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"Receipt":{"Write":{"Scope":{"ProfileID":"profile","BackendGeneration":"generation-1"},"Root":{"Device":1,"Inode":3,"OwnerUID":501},"PreviousRevision":3,"Revision":4,"Turns":[{"Binding":{"ProfileID":"profile","BackendGeneration":"generation-1","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":1,"ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TurnGeneration":1},"Snapshot":{"Identity":{"ProfileID":"profile","OwnerID":"owner","SessionID":"session","TaskID":"task","TurnID":"turn","OperationID":"operation","Generation":1},"Phase":"cancelled","Reserved":false,"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Bound":false,"Binding":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Document":{"ProviderState":"","ViewID":"","ViewGeneration":0,"DocumentGeneration":0,"ConversationID":""}},"SendIntent":false,"Accepted":false,"DeltaCount":0,"LastSequence":0,"OutstandingCallID":"","HasResult":true,"Result":{"ID":"result","Outcome":"cancelled","Code":"NOT_DISPATCHED"},"DeliveryAcknowledged":true,"LifecycleSettled":true},"AcknowledgedRevision":3,"SettledRevision":0,"ReleasedRevision":0,"Quiescence":{"Binding":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Document":{"ProviderState":"","ViewID":"","ViewGeneration":0,"DocumentGeneration":0,"ConversationID":""}},"ResultID":"","Sequence":0,"Confirmed":false},"Disposal":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"ResultID":"","Confirmed":false}}]},"PublicationDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"ACK":{"Publication":{"Binding":{"ProfileID":"profile","BackendGeneration":"generation-1","BuildID":"build","HostLifetimeID":"host-1","ChildLaunchID":"child-1","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":3,"OwnerUID":501}},"HandoffID":"handoff-1","ReceiptDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}},"Terminal":{"Publication":{"Binding":{"ProfileID":"profile","BackendGeneration":"generation-1","BuildID":"build","HostLifetimeID":"host-1","ChildLaunchID":"child-1","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":3,"OwnerUID":501}},"HandoffID":"handoff-1","ReceiptDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"KnownACKDigest":[178,212,88,29,76,68,20,221,219,92,111,131,7,255,215,244,11,233,149,11,78,165,232,174,158,164,125,115,179,141,120,143],"Kind":"NORMAL_EXIT","StopMode":"GRACEFUL_STOP","ExitCode":0,"Signal":""},"Consumption":{"PreviousHostDrainConfirmed":true,"Next":{"ProfileID":"profile","BackendGeneration":"generation-2"},"NextBinding":{"ProfileID":"profile","BackendGeneration":"generation-2","BuildID":"build","HostLifetimeID":"host-2","ChildLaunchID":"child-2","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":3,"OwnerUID":501}},"AttemptID":"attempt-2"}}`
	last := nextRecord(t, nextRecord(t, nextRecord(t, cancelledRecordFixture())))
	for name, tc := range map[string]struct {
		value handoff.Record
		want  string
	}{"RecordCaptured": {recordFixture(), captured}, "RecordConsumed": {last, consumed}} {
		got, err := encode(tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", name, got, err)
		}
		read, err := decode([]byte(tc.want))
		if err != nil || !reflect.DeepEqual(read, tc.value) {
			t.Error(name, "record written today no longer reads", err)
		}
	}
}

func TestAdjacencyRequiresCaptureFirst(t *testing.T) {
	store := repoFixture(&memoryDisk{})

	first := recordFixture()
	ack := nextRecord(t, first)
	if !store.owner.follows(&handoff.Head{}, nil, first) || store.owner.follows(&handoff.Head{}, nil, ack) {
		t.Fatal("only capture can start the chain")
	}
}
