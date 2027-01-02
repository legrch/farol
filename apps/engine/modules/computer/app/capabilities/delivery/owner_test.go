package delivery

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strconv"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// These ports are pure policy fixtures, not native, filesystem or provider proof.
type memoryStore struct {
	snapshot  delivery.Snapshot
	saves     int
	loads     int
	unrelated string
	loadHook  func(context.Context)
	saveHook  func(context.Context, delivery.Change) (delivery.Saved, error)
}

func (m *memoryStore) LoadDelivery(ctx context.Context) (delivery.Snapshot, error) {
	m.loads++
	if m.loadHook != nil {
		m.loadHook(ctx)
	}
	return m.snapshot.Clone(), nil
}

func (m *memoryStore) SaveDelivery(ctx context.Context, c delivery.Change) (delivery.Saved, error) {
	m.saves++
	if m.saveHook != nil {
		return m.saveHook(ctx, c)
	}
	return m.commit(c), nil
}

// check is what a passed check of the folder leaves.
func (m *memoryStore) check(folder string) {
	m.snapshot.Revision++
	m.snapshot.VerificationInvalidated, m.snapshot.Checked = false, folder
	m.snapshot.Folders = maps.Clone(m.snapshot.Folders)
	m.snapshot.Folders[folder] = strconv.FormatUint(m.snapshot.Revision, 10)
}

// approved are the folders of the tests, none of them checked.
func approved() map[string]string {
	return map[string]string{
		fixtureID("workspace"): "",
		fixtureID("elsewhere"): "",
	}
}

func (m *memoryStore) commit(c delivery.Change) delivery.Saved {
	if !c.Expected.Same(m.snapshot) {
		return delivery.Saved{Written: document.NotWritten}
	}
	m.snapshot.Revision++
	m.snapshot.Pending = c.Next.Clone()
	m.snapshot.VerificationInvalidated = m.snapshot.VerificationInvalidated || c.InvalidateVerification
	if c.InvalidateVerification {
		m.snapshot.Checked = ""
	}
	readback := m.snapshot.Clone()
	return delivery.Saved{
		Written:  document.Committed,
		Readback: &readback,
	}
}

type outcomePort struct {
	observes    int
	selected    mutation.SettingsSelection
	observation capabilityport.EditObservation
	out         *mutation.Outcome
	err         error
}

func (*outcomePort) Execute(context.Context, capabilityport.SettingsEditsExecuteParams) (*mutation.Outcome, error) {
	panic("observing a saved edit must never execute it")
}

func (o *outcomePort) Observe(_ context.Context, params capabilityport.SettingsEditsObserveParams) (*mutation.Outcome, error) {
	o.observes++
	o.selected = params.Selected
	o.observation = params.Observation
	return o.out, o.err
}

// Deterministic lowercase UUIDv4-shaped fixtures only; no UUID authority or
// native identity evidence is claimed by these pure tests.
func fixtureID(label string) string {
	bytes := sha256.Sum256([]byte(label))
	bytes[6] = bytes[6]&0x0f | 0x40
	bytes[8] = bytes[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", bytes[:4], bytes[4:6], bytes[6:8], bytes[8:10], bytes[10:16])
}

func setup(t *testing.T) (*owner, *memoryStore, *outcomePort) {
	t.Helper()
	named := delivery.Identity{
		ProfileID:  fixtureID("profile"),
		OwnerID:    "owner",
		ComputerID: fixtureID("computer"),
		Generation: 7,
	}
	store := &memoryStore{
		snapshot: delivery.Snapshot{
			Revision: 10,
			Current:  named,
			Folders:  approved(),
		},
		unrelated: "preserved",
	}
	outcomes := &outcomePort{}
	service, err := newOwner(named, store, outcomes)
	if err != nil {
		t.Fatal(err)
	}
	return service, store, outcomes
}

// restore sets up the saved pending document that a previous owner left on disk.
func restore(t *testing.T, s *owner, id string) delivery.Pending {
	t.Helper()
	p := retained(s.identity)
	p.OperationID = fixtureID(id)
	p.ComputerGeneration = s.identity.Generation
	s.store.(*memoryStore).snapshot.Pending = &p
	return p
}

func completed(p delivery.Pending) *mutation.Outcome {
	hash := p.BeforeSHA256
	return &mutation.Outcome{
		OperationID:        p.OperationID,
		WorkspaceID:        p.WorkspaceID,
		ComputerGeneration: p.ComputerGeneration,
		Phase:              "completed",
		Publication:        "durable",
		Receipt: &mutation.Receipt{
			Operation:    "edit",
			RelativePath: p.RelativePath,
			Bytes:        12,
			Replacements: 1,
			BeforeSHA256: &hash,
			AfterSHA256:  strings.Repeat("b", 64),
		},
	}
}

func offered(t *testing.T, s *owner, o *outcomePort, p delivery.Pending) *receipt {
	t.Helper()
	o.out = completed(p)
	if _, err := s.observe(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	r, err := s.offer(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func requireError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("error = %v, want %v", got, want)
	}
}

// The fence of an uncertain edit stands until its receipt was acknowledged and
// the folder was checked after that. The edit itself stays what it was.
func TestOutcomeRetentionAndUIACKCannotSettleEffectFence(t *testing.T) {
	for _, mode := range []string{"memory-completed", "memory-failed", "durable-unknown", "memory-unknown", "missing", "error"} {
		t.Run(mode, func(t *testing.T) {
			s, store, o := setup(t)
			p := restore(t, s, "op")
			switch mode {
			case "memory-completed":
				o.out = completed(p)
				o.out.Publication = "memory_only"
			case "memory-failed":
				o.out = completed(p)
				o.out.Phase = "failed"
				o.out.Publication = "memory_only"
				o.out.Receipt = nil
				o.out.Failure = &mutation.Failure{
					Code:   "WORKSPACE_EDIT_NO_MATCH",
					Source: "native-workspace",
				}
			case "durable-unknown":
				o.out = p.Unknown()
				o.out.Publication = "durable"
			case "memory-unknown":
				o.out = p.Unknown()
			case "error":
				o.err = errors.New("transport failure")
			}
			out, err := s.observe(context.Background(), p)
			if err != nil {
				t.Fatal(err)
			}
			exact := out.Clone()
			if mode == "missing" || mode == "error" {
				if out.Phase != "outcome_unknown" || out.Publication != "memory_only" {
					t.Fatal("missing/error became not_admitted")
				}
			}
			o.out = completed(p)
			o.err = nil
			out, err = s.observe(context.Background(), p)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(out, exact) || o.observes != 1 {
				t.Fatal("original uncertainty/result was replaced")
			}
			r, err := s.offer(context.Background(), p)
			if err != nil {
				t.Fatal(err)
			}
			requireError(t, s.ack(context.Background(), &receipt{pending: p}), errInvalid)
			if err = s.ack(context.Background(), r); err != nil {
				t.Fatal(err)
			}
			if store.snapshot.Pending != nil || !store.snapshot.VerificationInvalidated {
				t.Fatal("uncertainty UI delivery or invalidation lost")
			}
			fenced := func(when string) {
				t.Helper()
				if err := s.freeze(context.Background()); !errors.Is(err, errEffectUnsettled) {
					t.Fatal(when, err)
				}
				s.retired = false // The next look is another run of the same.
			}
			fenced("before the folder's check")
			// A check that failed takes the mark away too, and proves nothing.
			store.snapshot.VerificationInvalidated = false
			fenced("after a check that failed")
			store.check(fixtureID("workspace"))
			next := restore(t, s, "next")
			// Its own result is judged alone, and the first one is not touched.
			settled := offered(t, s, o, next)
			if err = s.ack(context.Background(), settled); err != nil {
				t.Fatal(err)
			}
			if out, err = s.observe(context.Background(), p); err != nil || !reflect.DeepEqual(out, exact) {
				t.Fatal("the uncertain edit became known", out, err)
			}
			if err = s.freeze(context.Background()); err != nil {
				t.Fatal("retirement after the folder's check:", err)
			}
		})
	}
}

func TestRetentionBoundAndDistinctReceiptProjection(t *testing.T) {
	s, store, o := setup(t)
	seen := map[*receipt]bool{}
	for i := range maxAttempts {
		p := restore(t, s, fmt.Sprintf("op-%d", i))
		r := offered(t, s, o, p)
		if seen[r] {
			t.Fatal("one receipt for two edits")
		}
		seen[r] = true
		if err := s.ack(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	saves := store.saves
	_, err := s.offer(context.Background(), restore(t, s, "overflow"))
	requireError(t, err, errCapacity)
	if store.saves != saves || len(s.attempts) != maxAttempts {
		t.Fatal("retention bound violated")
	}
}
