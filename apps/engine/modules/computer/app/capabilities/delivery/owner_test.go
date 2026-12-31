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
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// These ports are pure policy fixtures, not native, filesystem or provider proof.
type fixedClock struct{}

func (fixedClock) Now() time.Time { return time.UnixMilli(1791100800123) }

type memoryStore struct {
	snapshot     delivery.Snapshot
	saves, loads int
	unrelated    string
	loadHook     func(context.Context)
	saveHook     func(context.Context, delivery.Change) (delivery.Saved, error)
}

func (m *memoryStore) Load(ctx context.Context) (delivery.Snapshot, error) {
	m.loads++
	if m.loadHook != nil {
		m.loadHook(ctx)
	}
	return m.snapshot.Clone(), nil
}

func (m *memoryStore) CompareAndSet(ctx context.Context, c delivery.Change) (delivery.Saved, error) {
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
	return map[string]string{fixtureID("workspace"): "", fixtureID("elsewhere"): ""}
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
	return delivery.Saved{Written: document.Committed, Readback: &readback}
}

type outcomePort struct {
	executes, observes int
	selected           mutation.SettingsSelection
	request            capability.EditInput
	observation        capability.EditObservation
	out                *mutation.Outcome
	err                error
	executeHook        func()
}

func (o *outcomePort) Execute(_ context.Context, s mutation.SettingsSelection, r capability.EditInput) (*mutation.Outcome, error) {
	o.executes++
	o.selected = s
	o.request = r
	if o.executeHook != nil {
		o.executeHook()
	}
	return o.out, o.err
}

func (o *outcomePort) Observe(_ context.Context, s mutation.SettingsSelection, r capability.EditObservation) (*mutation.Outcome, error) {
	o.observes++
	o.selected = s
	o.observation = r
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
	named := delivery.Identity{ProfileID: fixtureID("profile"), OwnerID: "owner", ComputerID: fixtureID("computer"), Generation: 7}
	store := &memoryStore{snapshot: delivery.Snapshot{Revision: 10, Current: named, Folders: approved()}, unrelated: "preserved"}
	outcomes := &outcomePort{}
	service, err := newOwner(named, store, outcomes, fixedClock{})
	if err != nil {
		t.Fatal(err)
	}
	return service, store, outcomes
}

func request() capability.EditInput {
	return capability.EditInput{WorkspaceID: fixtureID("workspace"), Operation: mutation.Edit{RelativePath: "file.txt", ExpectedSHA256: strings.Repeat("a", 64), Edits: []mutation.TextEdit{{OldText: "before", NewText: "after"}}}}
}

func selected(s *owner, id string) mutation.SettingsSelection {
	return mutation.SettingsSelection{OperationID: fixtureID(id), ProfileID: s.identity.ProfileID, OwnerID: s.identity.OwnerID, ComputerID: s.identity.ComputerID, ComputerGeneration: s.identity.Generation}
}

func begin(t *testing.T, s *owner, id string) *permit {
	t.Helper()
	p, err := s.begin(context.Background(), selected(s, id), request())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func completed(p delivery.Pending) *mutation.Outcome {
	hash := p.BeforeSHA256
	return &mutation.Outcome{OperationID: p.OperationID, WorkspaceID: p.WorkspaceID, ComputerGeneration: p.ComputerGeneration, Phase: "completed", Publication: "durable", Receipt: &mutation.Receipt{Operation: "edit", RelativePath: p.RelativePath, Bytes: 12, Replacements: 1, BeforeSHA256: &hash, AfterSHA256: strings.Repeat("b", 64)}}
}

func offered(t *testing.T, s *owner, o *outcomePort, p *permit) *receipt {
	t.Helper()
	o.out = completed(p.Binding())
	if _, err := s.execute(context.Background(), p, reserved(p)); err != nil {
		t.Fatal(err)
	}
	r, err := s.offer(context.Background(), p.Binding())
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

// reserved is the publication of the edit's generation, as the delivery reserves
// it for the dispatch.
func reserved(p *permit) identity.Publication {
	return identity.Publication{Generation: strconv.FormatUint(p.Binding().ComputerGeneration, 10)}
}

// The fence of an uncertain edit stands until its receipt was acknowledged and
// the folder was checked after that. The edit itself stays what it was.
func TestOutcomeRetentionAndUIACKCannotSettleEffectFence(t *testing.T) {
	for _, mode := range []string{"memory-completed", "memory-failed", "durable-unknown", "memory-unknown", "missing", "error"} {
		t.Run(mode, func(t *testing.T) {
			s, store, o := setup(t)
			p := begin(t, s, "op")
			switch mode {
			case "memory-completed":
				o.out = completed(p.Binding())
				o.out.Publication = "memory_only"
			case "memory-failed":
				o.out = completed(p.Binding())
				o.out.Phase = "failed"
				o.out.Publication = "memory_only"
				o.out.Receipt = nil
				o.out.Failure = &mutation.Failure{Code: "WORKSPACE_EDIT_NO_MATCH", Source: "native-workspace"}
			case "durable-unknown":
				o.out = p.Binding().Unknown()
				o.out.Publication = "durable"
			case "memory-unknown":
				o.out = p.Binding().Unknown()
			case "error":
				o.err = errors.New("transport failure")
			}
			out, err := s.execute(context.Background(), p, reserved(p))
			if err != nil {
				t.Fatal(err)
			}
			exact := out.Clone()
			if mode == "missing" || mode == "error" {
				if out.Phase != "outcome_unknown" || out.Publication != "memory_only" {
					t.Fatal("missing/error became not_admitted")
				}
			}
			o.out = completed(p.Binding())
			o.err = nil
			out, err = s.observe(context.Background(), p.Binding())
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(out, exact) || o.observes != 0 {
				t.Fatal("original uncertainty/result was replaced")
			}
			r, err := s.offer(context.Background(), p.Binding())
			if err != nil {
				t.Fatal(err)
			}
			requireError(t, s.ack(context.Background(), &receipt{pending: p.Binding()}), errInvalid)
			if err = s.ack(context.Background(), r); err != nil {
				t.Fatal(err)
			}
			if store.snapshot.Pending != nil || !store.snapshot.VerificationInvalidated {
				t.Fatal("uncertainty UI delivery or invalidation lost")
			}
			fenced := func(when string) {
				t.Helper()
				if _, err := s.begin(context.Background(), selected(s, "next"), request()); !errors.Is(err, errEffectUnsettled) {
					t.Fatal(when, err)
				}
				if err := s.freeze(context.Background()); !errors.Is(err, errEffectUnsettled) {
					t.Fatal(when, err)
				}
				s.retired = false // The next look is another run of the same.
			}
			fenced("before the folder's check")
			// A check that failed takes the mark away too, and proves nothing.
			store.snapshot.VerificationInvalidated = false
			fenced("after a check that failed")
			store.check(request().WorkspaceID)
			_, err = s.begin(context.Background(), selected(s, "op"), request())
			requireError(t, err, errConsumed)
			next := begin(t, s, "next")
			// Its own result is judged alone, and the first one is not touched.
			settled := offered(t, s, o, next)
			if err = s.ack(context.Background(), settled); err != nil {
				t.Fatal(err)
			}
			if out, err = s.observe(context.Background(), p.Binding()); err != nil || !reflect.DeepEqual(out, exact) {
				t.Fatal("the uncertain edit became known", out, err)
			}
			if o.executes != 2 || o.selected.OperationID != fixtureID("next") {
				t.Fatal("the uncertain edit was sent again", o.executes)
			}
			if err = s.freeze(context.Background()); err != nil {
				t.Fatal("retirement after the folder's check:", err)
			}
		})
	}
}

func TestRetentionBoundAndDistinctReceiptProjection(t *testing.T) {
	s, store, o := setup(t)
	ids := map[string]bool{}
	for i := range maxAttempts {
		p := begin(t, s, fmt.Sprintf("op-%d", i))
		r := offered(t, s, o, p)
		if ids[r.ID()] {
			t.Fatal("duplicate receipt projection")
		}
		ids[r.ID()] = true
		if err := s.ack(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	saves := store.saves
	_, err := s.begin(context.Background(), selected(s, "overflow"), request())
	requireError(t, err, errCapacity)
	if store.saves != saves || len(s.attempts) != maxAttempts {
		t.Fatal("retention bound violated")
	}
}
