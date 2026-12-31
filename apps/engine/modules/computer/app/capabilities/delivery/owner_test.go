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
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// These ports are pure policy fixtures, not native, filesystem or provider proof.
type fixedClock struct{}

func (fixedClock) Now() time.Time { return time.UnixMilli(1791100800123) }

type memoryStore struct {
	snapshot     delivery.Snapshot
	saves, loads int
	unrelated    string
	loadHook     func(context.Context)
	saveHook     func(context.Context, delivery.Change) (SaveResult, error)
}

func (m *memoryStore) Load(ctx context.Context) (delivery.Snapshot, error) {
	m.loads++
	if m.loadHook != nil {
		m.loadHook(ctx)
	}
	return m.snapshot.Clone(), nil
}
func (m *memoryStore) CompareAndSet(ctx context.Context, c delivery.Change) (SaveResult, error) {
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

func (m *memoryStore) commit(c delivery.Change) SaveResult {
	if !c.Expected.Same(m.snapshot) {
		return SaveResult{Publication: delivery.NotWritten}
	}
	m.snapshot.Revision++
	m.snapshot.Pending = c.Next.Clone()
	m.snapshot.VerificationInvalidated = m.snapshot.VerificationInvalidated || c.InvalidateVerification
	if c.InvalidateVerification {
		m.snapshot.Checked = ""
	}
	readback := m.snapshot.Clone()
	return SaveResult{Publication: delivery.Committed, Readback: &readback}
}

type outcomePort struct {
	executes, observes int
	selected           capability.EditSelection
	request            capability.EditInput
	observation        capability.EditObservation
	out                *Outcome
	err                error
	executeHook        func()
}

func (o *outcomePort) Execute(_ context.Context, s capability.EditSelection, r capability.EditInput) (*Outcome, error) {
	o.executes++
	o.selected = s
	o.request = r
	if o.executeHook != nil {
		o.executeHook()
	}
	return o.out, o.err
}
func (o *outcomePort) Observe(_ context.Context, s capability.EditSelection, r capability.EditObservation) (*Outcome, error) {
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
	identity := Identity{ProfileID: fixtureID("profile"), OwnerID: "owner", ComputerID: fixtureID("computer"), Generation: 7}
	store := &memoryStore{snapshot: delivery.Snapshot{Revision: 10, Current: identity, Folders: approved()}, unrelated: "preserved"}
	outcomes := &outcomePort{}
	service, err := newOwner(identity, store, outcomes, fixedClock{}, &sync.Mutex{})
	if err != nil {
		t.Fatal(err)
	}
	return service, store, outcomes
}
func request() capability.EditInput {
	return capability.EditInput{WorkspaceID: fixtureID("workspace"), Operation: Edit{RelativePath: "file.txt", ExpectedSHA256: strings.Repeat("a", 64), Edits: []state.TextEdit{{OldText: "before", NewText: "after"}}}}
}
func selected(s *owner, id string) capability.EditSelection {
	return capability.EditSelection{OperationID: fixtureID(id), ProfileID: s.identity.ProfileID, OwnerID: s.identity.OwnerID, ComputerID: s.identity.ComputerID, ComputerGeneration: s.identity.Generation}
}
func begin(t *testing.T, s *owner, id string) *permit {
	t.Helper()
	p, err := s.begin(context.Background(), selected(s, id), request())
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func completed(p Pending) *Outcome {
	hash := p.BeforeSHA256
	return &Outcome{OperationID: p.OperationID, WorkspaceID: p.WorkspaceID, ComputerGeneration: p.ComputerGeneration, Phase: "completed", Publication: "durable", Receipt: &state.EffectReceipt{Operation: "edit", RelativePath: p.RelativePath, Bytes: 12, Replacements: 1, BeforeSHA256: &hash, AfterSHA256: strings.Repeat("b", 64)}}
}
func offered(t *testing.T, s *owner, o *outcomePort, p *permit) *receipt {
	t.Helper()
	o.out = completed(p.Binding())
	if _, err := s.execute(context.Background(), p); err != nil {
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

func TestConcurrentBeginOnePending(t *testing.T) {
	s, store, _ := setup(t)
	var wg sync.WaitGroup
	results := make(chan *permit, 32)
	errs := make(chan error, 32)
	for i := range 32 {
		wg.Go(func() {
			p, err := s.begin(context.Background(), selected(s, fmt.Sprintf("op-%d", i)), request())
			results <- p
			errs <- err
		})
	}
	wg.Wait()
	close(results)
	close(errs)
	successes := 0
	for p := range results {
		if p != nil {
			successes++
		}
	}
	for err := range errs {
		if err != nil {
			requireError(t, err, errConflict)
		}
	}
	if successes != 1 || store.saves != 1 || store.snapshot.Pending == nil {
		t.Fatalf("successes=%d saves=%d pending=%v", successes, store.saves, store.snapshot.Pending)
	}
}

func TestOriginalEditAndSingleConsumedAttempt(t *testing.T) {
	s, store, o := setup(t)
	original := request()
	p, err := s.begin(context.Background(), selected(s, "op"), original)
	if err != nil {
		t.Fatal(err)
	}
	original.Operation.Edits[0].NewText = "changed by caller"
	binding := p.Binding()
	binding.RelativePath = "changed.txt"
	o.out = completed(p.Binding())
	store.loadHook = func(context.Context) {
		if !p.consumed || !reflect.DeepEqual(p.request, capability.EditInput{}) {
			t.Error("permit not consumed before asynchronous Load")
		}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for range 20 {
		wg.Go(func() { _, err := s.execute(context.Background(), p); errs <- err })
	}
	wg.Wait()
	close(errs)
	successes := 0
	for err := range errs {
		if err == nil {
			successes++
		} else {
			requireError(t, err, errConsumed)
		}
	}
	if successes != 1 || o.executes != 1 {
		t.Fatalf("successes=%d executes=%d", successes, o.executes)
	}
	if !reflect.DeepEqual(o.request, request()) || o.selected != s.selection(p.Binding()) {
		t.Fatalf("original request/selection changed: %+v %+v", o.request, o.selected)
	}
	if store.snapshot.Pending.RelativePath != "file.txt" || store.snapshot.Pending.Backend != "go-owner-v2" || store.snapshot.Pending.SubmittedAt != "2026-10-04T08:00:00.123Z" {
		t.Fatalf("unexpected tuple: %+v", store.snapshot.Pending)
	}
}

func TestCopiedAndCrossedPermits(t *testing.T) {
	s, _, o := setup(t)
	p := begin(t, s, "op")
	copy := *p
	_, err := s.execute(context.Background(), &copy)
	requireError(t, err, errConsumed)
	other, _, _ := setup(t)
	_, err = other.execute(context.Background(), p)
	requireError(t, err, errConsumed)
	if o.executes != 0 {
		t.Fatal("forged permit dispatched")
	}
	offered(t, s, o, p)
}

func TestBeginRefusesExistingAndStaleCAS(t *testing.T) {
	for _, mode := range []string{"existing", "foreign-profile", "stale-revision", "foreign-race"} {
		t.Run(mode, func(t *testing.T) {
			s, store, o := setup(t)
			switch mode {
			case "existing", "foreign-profile":
				p := begin(t, s, "existing")
				value := p.Binding()
				if mode == "foreign-profile" {
					value.ProfileID = fixtureID("foreign")
				}
				store.snapshot.Pending = &value
			case "stale-revision", "foreign-race":
				store.saveHook = func(_ context.Context, c delivery.Change) (SaveResult, error) {
					store.snapshot.Revision++
					if mode == "foreign-race" {
						p := Pending{Backend: "go-owner-v2", OperationID: fixtureID("foreign"), ProfileID: fixtureID("profile"), WorkspaceID: fixtureID("workspace"), RelativePath: "other.txt", ComputerGeneration: 7, BeforeSHA256: strings.Repeat("c", 64), SubmittedAt: "2026-10-04T00:00:00Z"}
						store.snapshot.Pending = &p
					}
					return store.commit(c), nil
				}
			}
			before := store.snapshot.Pending.Clone()
			permit, err := s.begin(context.Background(), selected(s, "new"), request())
			if permit != nil || err == nil || o.executes != 0 {
				t.Fatalf("admitted refusal: %v %v", permit, err)
			}
			if mode == "existing" || mode == "foreign-profile" {
				if !before.Same(store.snapshot.Pending) || store.saves != 1 {
					t.Fatal("existing pending overwritten")
				}
			}
			if mode == "stale-revision" || mode == "foreign-race" {
				requireError(t, err, errNotWritten)
				if s.publicationFence {
					t.Fatal("proven refusal classified unknown")
				}
				if err := s.freeze(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestBeginPublicationAmbiguityNeverPermitsExecution(t *testing.T) {
	for _, mode := range []string{"error-before", "error-after", "unknown-before", "unknown-after", "zero", "missing-readback", "wrong-readback", "not-written-with-readback"} {
		t.Run(mode, func(t *testing.T) {
			s, store, o := setup(t)
			store.saveHook = func(_ context.Context, c delivery.Change) (SaveResult, error) {
				switch mode {
				case "error-before":
					return SaveResult{}, errors.New("storage failed before uncertain boundary")
				case "error-after":
					out := store.commit(c)
					return out, errors.New("reply lost")
				case "unknown-before":
					return SaveResult{Publication: delivery.Unknown}, nil
				case "unknown-after":
					store.commit(c)
					return SaveResult{Publication: delivery.Unknown}, nil
				case "zero":
					return SaveResult{}, nil
				case "missing-readback":
					return SaveResult{Publication: delivery.Committed}, nil
				case "wrong-readback":
					out := store.commit(c)
					out.Readback.Revision++
					return out, nil
				default:
					out := store.commit(c)
					out.Publication = delivery.NotWritten
					return out, nil
				}
			}
			p, err := s.begin(context.Background(), selected(s, "op"), request())
			requireError(t, err, errFenced)
			if p != nil {
				t.Fatal("uncertain Begin issued permit")
			}
			// Even apparently complete/empty bytes cannot repair this lifetime.
			store.snapshot.Pending = nil
			store.snapshot.Revision++
			loads := store.loads
			_, err = s.begin(context.Background(), selected(s, "next"), request())
			requireError(t, err, errFenced)
			_, err = s.execute(context.Background(), p)
			requireError(t, err, errConsumed)
			requireError(t, s.freeze(context.Background()), errFenced)
			if store.loads != loads || store.saves != 1 || o.executes != 0 {
				t.Fatal("uncertain publication was reloaded/retried/dispatched")
			}
		})
	}
}

func TestRestoredPendingObserverOnlyAndOriginalGeneration(t *testing.T) {
	original, store, o := setup(t)
	p := begin(t, original, "op")
	restored, err := newOwner(original.identity, store, o, fixedClock{}, &sync.Mutex{})
	if err != nil {
		t.Fatal(err)
	}
	store.snapshot.Current.Generation++
	o.out = completed(p.Binding())
	out, err := restored.observe(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if out.ComputerGeneration != 7 || o.selected.ComputerGeneration != 7 || o.observation.RelativePath != "file.txt" {
		t.Fatal("observation rebound original generation/path")
	}
	_, err = restored.execute(context.Background(), p)
	requireError(t, err, errConsumed)
	_, err = restored.begin(context.Background(), selected(restored, "next"), request())
	requireError(t, err, errConflict)
	r, err := restored.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = restored.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if o.executes != 0 || store.saves != 2 {
		t.Fatal("restore minted execution or extra save")
	}
}

func TestFreshExecutionRequiresEntirePendingAndIdentity(t *testing.T) {
	for _, mode := range []string{"operation", "path", "sha", "submitted", "generation", "computer", "owner", "profile", "absent"} {
		t.Run(mode, func(t *testing.T) {
			s, store, o := setup(t)
			p := begin(t, s, "op")
			switch mode {
			case "operation":
				store.snapshot.Pending.OperationID = fixtureID("other")
			case "path":
				store.snapshot.Pending.RelativePath = "other.txt"
			case "sha":
				store.snapshot.Pending.BeforeSHA256 = strings.Repeat("c", 64)
			case "submitted":
				store.snapshot.Pending.SubmittedAt = "2026-10-04T01:00:00Z"
			case "generation":
				store.snapshot.Current.Generation++
			case "computer":
				store.snapshot.Current.ComputerID = fixtureID("other")
			case "owner":
				store.snapshot.Current.OwnerID = "other"
			case "profile":
				store.snapshot.Current.ProfileID = fixtureID("other")
			case "absent":
				store.snapshot.Pending = nil
			}
			_, err := s.execute(context.Background(), p)
			if err == nil {
				t.Fatal("stale execution allowed")
			}
			_, err = s.execute(context.Background(), p)
			requireError(t, err, errConsumed)
			if o.executes != 0 {
				t.Fatal("stale/foreign pending dispatched")
			}
		})
	}
}

func TestOfferAndACKExactReceipt(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	_, err := s.offer(context.Background(), p.Binding())
	requireError(t, err, errNotReady)
	requireError(t, s.ack(context.Background(), &receipt{pending: p.Binding()}), errInvalid)
	if store.saves != 1 || o.observes != 0 {
		t.Fatal("premature delivery saved/read outcome")
	}
	r := offered(t, s, o, p)
	copy := *r
	requireError(t, s.ack(context.Background(), &copy), errInvalid)
	other, _, _ := setup(t)
	requireError(t, other.ack(context.Background(), r), errInvalid)
	if store.snapshot.Pending == nil || store.saves != 1 {
		t.Fatal("offer/forged receipt cleared pending")
	}
	if r.ID() == "" || r.Retention() != durable || r.Binding() != p.Binding() {
		t.Fatal("receipt correlation lost")
	}
	// Caller edits to the projected result never change offered receipt authority.
	projected := r.Outcome()
	projected.Receipt.RelativePath = "other.txt"
	*projected.Receipt.BeforeSHA256 = strings.Repeat("c", 64)
	o.out.Receipt.RelativePath = "mutated port result"
	if r.Outcome().Receipt.RelativePath != "file.txt" || *r.Outcome().Receipt.BeforeSHA256 != p.Binding().BeforeSHA256 {
		t.Fatal("receipt aliases caller/port result")
	}
	store.snapshot.Revision += 5
	store.unrelated = "new unrelated value"
	if err = s.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	loads, saves := store.loads, store.saves
	if err = s.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	out, err := s.observe(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if again != r || out.Receipt.RelativePath != "file.txt" || store.loads != loads || store.saves != saves || store.saves != 2 || store.unrelated != "new unrelated value" {
		t.Fatal("known ACK replay reread/saved or changed unrelated configuration")
	}
	if err = s.freeze(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestACKNeverClearsNewOrForeignPending(t *testing.T) {
	for _, mode := range []string{"new", "same-id-new-sha", "same-id-new-time", "absent", "cas-race"} {
		t.Run(mode, func(t *testing.T) {
			s, store, o := setup(t)
			p := begin(t, s, "op")
			r := offered(t, s, o, p)
			switch mode {
			case "new":
				store.snapshot.Pending.OperationID = fixtureID("new")
			case "same-id-new-sha":
				store.snapshot.Pending.BeforeSHA256 = strings.Repeat("c", 64)
			case "same-id-new-time":
				store.snapshot.Pending.SubmittedAt = "2026-10-04T01:00:00Z"
			case "absent":
				store.snapshot.Pending = nil
			case "cas-race":
				store.saveHook = func(_ context.Context, c delivery.Change) (SaveResult, error) {
					store.snapshot.Revision++
					store.snapshot.Pending.OperationID = fixtureID("new")
					return store.commit(c), nil
				}
			}
			err := s.ack(context.Background(), r)
			if mode == "cas-race" {
				requireError(t, err, errNotWritten)
				requireError(t, s.ack(context.Background(), r), errNotWritten)
				if store.saves != 2 {
					t.Fatal("proven refusal retried")
				}
			} else {
				requireError(t, err, errConflict)
				if store.saves != 1 {
					t.Fatal("stale receipt saved")
				}
			}
			if mode != "absent" && store.snapshot.Pending == nil {
				t.Fatal("foreign pending cleared")
			}
		})
	}
}

func TestLostACKPermanentlyFencesDespiteLaterReadback(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	r := offered(t, s, o, p)
	store.saveHook = func(_ context.Context, c delivery.Change) (SaveResult, error) {
		out := store.commit(c)
		return out, errors.New("ACK reply lost after commit")
	}
	requireError(t, s.ack(context.Background(), r), errFenced)
	if store.snapshot.Pending != nil {
		t.Fatal("fixture did not simulate effective clear")
	}
	// A later Load really looks cleared; no replay upgrades the unknown ACK.
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	loads := store.loads
	requireError(t, s.ack(context.Background(), r), errFenced)
	_, err := s.begin(context.Background(), selected(s, "next"), request())
	requireError(t, err, errFenced)
	requireError(t, s.freeze(context.Background()), errFenced)
	if store.loads != loads || store.saves != 2 || o.executes != 1 {
		t.Fatal("lost ACK retried or reread to success")
	}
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
				o.out.Failure = &state.OutcomeFailure{Code: "WORKSPACE_EDIT_NO_MATCH", Source: "native-workspace"}
			case "durable-unknown":
				o.out = p.Binding().Unknown()
				o.out.Publication = "durable"
			case "memory-unknown":
				o.out = p.Binding().Unknown()
			case "error":
				o.err = errors.New("transport failure")
			}
			out, err := s.execute(context.Background(), p)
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

// A check of the folder settles nothing that the window was not told or did not
// acknowledge.
func TestAFolderCheckLiftsNoFenceOfAnUnreadOutcome(t *testing.T) {
	for _, read := range []bool{false, true} {
		s, store, o := setup(t)
		p := begin(t, s, "op")
		o.out = p.Binding().Unknown()
		if _, err := s.execute(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		if read {
			if _, err := s.offer(context.Background(), p.Binding()); err != nil {
				t.Fatal(err)
			}
		}
		store.check(request().WorkspaceID)
		_, err := s.begin(context.Background(), selected(s, "next"), request())
		requireError(t, err, errEffectUnsettled)
		requireError(t, s.freeze(context.Background()), errEffectUnsettled)
		if o.executes != 1 {
			t.Fatal(read, "a second edit was sent")
		}
	}
}

// A passed check speaks for its own folder alone: beside an uncertain edit in one
// folder, the check of another lets an edit into that other, but none into the
// first, and no retirement passes for a clean one.
func TestTheCheckOfAnotherFolderSettlesNothingOfThisOne(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	o.out = p.Binding().Unknown()
	if _, err := s.execute(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	r, err := s.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	store.check(fixtureID("elsewhere"))
	_, err = s.begin(context.Background(), selected(s, "same folder"), request())
	requireError(t, err, errEffectUnsettled)
	requireError(t, s.freeze(context.Background()), errEffectUnsettled)
	s.retired = false // The next look is another run of the same.
	elsewhere := request()
	elsewhere.WorkspaceID = fixtureID("elsewhere")
	other, err := s.begin(context.Background(), selected(s, "other folder"), elsewhere)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ack(context.Background(), offered(t, s, o, other)); err != nil {
		t.Fatal(err)
	}
	requireError(t, s.freeze(context.Background()), errEffectUnsettled)
	s.retired = false
	store.check(p.Binding().WorkspaceID)
	if err = s.freeze(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// lost is an edit of unknown outcome in a folder, acknowledged by the window.
func lost(t *testing.T, s *owner, o *outcomePort, id, folder string) {
	t.Helper()
	edit := request()
	edit.WorkspaceID = folder
	p, err := s.begin(context.Background(), selected(s, id), edit)
	if err != nil {
		t.Fatal(err)
	}
	o.out = p.Binding().Unknown()
	if _, err = s.execute(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	r, err := s.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
}

// Two edits were lost in two folders. Each folder settles its own edit once it is
// checked, whichever came last, or once it is no longer approved.
func TestEachLostEditIsSettledByItsOwnFolder(t *testing.T) {
	first, second := fixtureID("workspace"), fixtureID("elsewhere")
	remove := func(m *memoryStore, folder string) {
		m.snapshot.Revision++
		m.snapshot.Folders = maps.Clone(m.snapshot.Folders)
		delete(m.snapshot.Folders, folder)
	}
	for name, row := range map[string]struct {
		after func(*memoryStore)
		clean bool
	}{
		"both checked, the first one first": {func(m *memoryStore) { m.check(first); m.check(second) }, true},
		"both checked, the first one last":  {func(m *memoryStore) { m.check(second); m.check(first) }, true},
		"one checked, the other removed":    {func(m *memoryStore) { m.check(second); remove(m, first) }, true},
		"both removed":                      {func(m *memoryStore) { remove(m, second); remove(m, first) }, true},
		"only the second checked":           {func(m *memoryStore) { m.check(second) }, false},
		"only the first removed":            {func(m *memoryStore) { remove(m, first) }, false},
	} {
		s, store, o := setup(t)
		lost(t, s, o, "one", first)
		// The check of the second folder admits an edit there.
		store.check(second)
		lost(t, s, o, "two", second)
		row.after(store)
		executes, saves := o.executes, store.saves
		if err := s.freeze(context.Background()); (err == nil) != row.clean {
			t.Error(name, err)
		}
		// Their owner judges its records after this, so each is read once more.
		read := 0
		if row.clean {
			read = 2
		}
		if o.observes != read || o.executes != executes || store.saves != saves {
			t.Error(name, o.observes, o.executes, store.saves)
		}
	}
}

// Retirement that cannot read whether the folder was checked is not a clean one.
func TestAnUnreadFolderCheckKeepsRetirementFenced(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	o.out = p.Binding().Unknown()
	if _, err := s.execute(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	r, err := s.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	store.check(request().WorkspaceID)
	ctx, cancel := context.WithCancel(context.Background())
	store.loadHook = func(context.Context) { cancel() }
	requireError(t, s.freeze(ctx), context.Canceled)
}

func TestRestoredMissingRecordUnknownNotAdmissionProof(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	restored, err := newOwner(s.identity, store, o, fixedClock{}, &sync.Mutex{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := restored.observe(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out, p.Binding().Unknown()) || o.executes != 0 {
		t.Fatal("missing record authorized not_admitted/execution")
	}
}

func TestPreparedObserveCannotOfferPrematureACK(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	restored, err := newOwner(s.identity, store, o, fixedClock{}, &sync.Mutex{})
	if err != nil {
		t.Fatal(err)
	}
	o.out = &Outcome{OperationID: fixtureID("op"), WorkspaceID: fixtureID("workspace"), ComputerGeneration: 7, Phase: "prepared", Publication: "durable"}
	_, err = restored.offer(context.Background(), p.Binding())
	requireError(t, err, errNotReady)
	o.out = completed(p.Binding())
	r, err := restored.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = restored.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
}

func TestMalformedOutcomeCannotOfferOrClear(t *testing.T) {
	for _, mode := range []string{"operation", "workspace", "generation", "publication", "phase", "path", "before-sha", "kind", "shape"} {
		t.Run(mode, func(t *testing.T) {
			s, store, o := setup(t)
			p := begin(t, s, "op")
			o.out = completed(p.Binding())
			switch mode {
			case "operation":
				o.out.OperationID = fixtureID("other")
			case "workspace":
				o.out.WorkspaceID = fixtureID("other")
			case "generation":
				o.out.ComputerGeneration++
			case "publication":
				o.out.Publication = "unknown"
			case "phase":
				o.out.Phase = "not_admitted"
			case "path":
				o.out.Receipt.RelativePath = "other"
			case "before-sha":
				*o.out.Receipt.BeforeSHA256 = strings.Repeat("c", 64)
			case "kind":
				o.out.Receipt.Operation = "write"
			case "shape":
				o.out.Failure = &state.OutcomeFailure{Code: "WORKSPACE_EDIT_NO_MATCH", Source: "native-workspace"}
			}
			_, err := s.execute(context.Background(), p)
			requireError(t, err, errInvalid)
			warning, offerErr := s.offer(context.Background(), p.Binding())
			if offerErr != nil {
				t.Fatal(offerErr)
			}
			if warning.Outcome().Phase != "outcome_unknown" || !store.snapshot.VerificationInvalidated {
				t.Fatal("malformed result did not require uncertainty invalidation")
			}
			requireError(t, s.ack(context.Background(), &receipt{pending: p.Binding()}), errInvalid)
			requireError(t, s.freeze(context.Background()), errEffectUnsettled)
			if store.saves != 2 || store.snapshot.Pending == nil {
				t.Fatal("malformed outcome cleared pending")
			}
		})
	}
}

func TestCancellationBeforeAndAfterPossiblePublication(t *testing.T) {
	for _, action := range []string{"begin", "ack"} {
		for _, when := range []string{"before-load", "during-load", "not-written", "after-commit"} {
			t.Run(action+"/"+when, func(t *testing.T) {
				s, store, o := setup(t)
				var r *receipt
				if action == "ack" {
					p := begin(t, s, "op")
					r = offered(t, s, o, p)
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				before := store.saves
				switch when {
				case "before-load":
					cancel()
				case "during-load":
					store.loadHook = func(context.Context) { cancel() }
				case "not-written":
					store.saveHook = func(context.Context, delivery.Change) (SaveResult, error) {
						cancel()
						return SaveResult{Publication: delivery.NotWritten}, nil
					}
				case "after-commit":
					store.saveHook = func(_ context.Context, c delivery.Change) (SaveResult, error) {
						out := store.commit(c)
						cancel()
						return out, nil
					}
				}
				var err error
				if action == "begin" {
					var p *permit
					p, err = s.begin(ctx, selected(s, "op"), request())
					if p != nil {
						t.Fatal("cancelled Begin minted permit")
					}
				} else {
					err = s.ack(ctx, r)
				}
				switch when {
				case "before-load", "during-load":
					requireError(t, err, context.Canceled)
					if store.saves != before || s.publicationFence {
						t.Fatal("prewrite cancellation saved/fenced")
					}
				case "not-written":
					requireError(t, err, errNotWritten)
					if s.publicationFence {
						t.Fatal("proven refusal became unknown")
					}
				case "after-commit":
					requireError(t, err, errFenced)
					requireError(t, s.freeze(context.Background()), errFenced)
				}
			})
		}
	}
}

func TestExecutionCancellationConsumesWithoutRetry(t *testing.T) {
	for _, when := range []string{"before-load", "during-load", "after-dispatch"} {
		t.Run(when, func(t *testing.T) {
			s, store, o := setup(t)
			p := begin(t, s, "op")
			o.out = completed(p.Binding())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch when {
			case "before-load":
				cancel()
			case "during-load":
				store.loadHook = func(context.Context) { cancel() }
			case "after-dispatch":
				o.executeHook = cancel
			}
			_, err := s.execute(ctx, p)
			requireError(t, err, context.Canceled)
			_, err = s.execute(context.Background(), p)
			requireError(t, err, errConsumed)
			if when == "after-dispatch" {
				if o.executes != 1 {
					t.Fatal("missing dispatch")
				}
				requireError(t, s.freeze(context.Background()), errEffectUnsettled)
			} else if o.executes != 0 {
				t.Fatal("cancelled attempt dispatched")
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

func TestRealEditValidationBeforeStorage(t *testing.T) {
	for _, mode := range []string{"path", "sha", "no-edits", "same-text", "missing-edit"} {
		t.Run(mode, func(t *testing.T) {
			s, store, _ := setup(t)
			r := request()
			e := r.Operation
			switch mode {
			case "path":
				e.RelativePath = "../escape"
			case "sha":
				e.ExpectedSHA256 = "not-a-sha"
			case "no-edits":
				e.Edits = nil
			case "same-text":
				e.Edits[0].NewText = e.Edits[0].OldText
			}
			r.Operation = e
			if mode == "missing-edit" {
				r.Operation = Edit{}
			}
			_, err := s.begin(context.Background(), selected(s, "op"), r)
			requireError(t, err, errInvalid)
			if store.loads != 0 || store.saves != 0 {
				t.Fatal("invalid request reached store")
			}
		})
	}
}

func TestInvalidationBeforeOfferingReceiptAndACKPreservesIt(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	o.err = errors.New("execution response lost")
	if _, err := s.execute(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	before := p.Binding()
	store.snapshot.Current.Generation++ // Older original binding still deliverable.
	calls := 0
	store.saveHook = func(_ context.Context, c delivery.Change) (SaveResult, error) {
		calls++
		if calls == 1 && (!c.InvalidateVerification || !c.Next.Same(&before) || !c.Expected.Pending.Same(&before)) {
			t.Fatal("unknown receipt did not request exact one-way invalidation")
		}
		if calls == 2 && (c.InvalidateVerification || c.Next != nil || !c.Expected.VerificationInvalidated) {
			t.Fatal("ACK changed invalidation policy or lost pending precondition")
		}
		return store.commit(c), nil
	}
	r, err := s.offer(context.Background(), before)
	if err != nil {
		t.Fatal(err)
	}
	if !store.snapshot.VerificationInvalidated || r.Binding() != before || r.Outcome().ComputerGeneration != 7 {
		t.Fatal("receipt issued without durable invalidation/original binding")
	}
	if err = s.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if !store.snapshot.VerificationInvalidated || store.snapshot.Pending != nil || store.unrelated != "preserved" {
		t.Fatal("ACK widened verification or changed unrelated configuration")
	}
	requireError(t, s.freeze(context.Background()), errEffectUnsettled)
	if calls != 2 {
		t.Fatal("invalidation or ACK repeated")
	}
}

// An invalidation that takes Shell away moves the approval generation by one.
// Any other move, and any move on a save that invalidates nothing, is not the
// writer's answer to this change.
func TestOnlyAnInvalidationMayMoveTheGenerationByOne(t *testing.T) {
	for name, move := range map[string]struct {
		invalidation, ack uint64
		offered, cleared  bool
	}{
		"moved with the invalidation": {invalidation: 1, offered: true, cleared: true},
		"moved two on":                {invalidation: 2},
		"moved on the clear":          {invalidation: 1, ack: 1, offered: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, store, o := setup(t)
			p := begin(t, s, "op")
			o.out = p.Binding().Unknown()
			if _, err := s.execute(context.Background(), p); err != nil {
				t.Fatal(err)
			}
			store.saveHook = func(_ context.Context, c delivery.Change) (SaveResult, error) {
				if c.InvalidateVerification {
					store.snapshot.Current.Generation += move.invalidation
					c.Expected.Current.Generation += move.invalidation
				} else {
					store.snapshot.Current.Generation += move.ack
					c.Expected.Current.Generation += move.ack
				}
				return store.commit(c), nil
			}
			r, err := s.offer(context.Background(), p.Binding())
			if (err == nil && r != nil) != move.offered || s.publicationFence == move.offered {
				t.Fatal("offer", r, err, s.publicationFence)
			}
			if !move.offered {
				return
			}
			if err = s.ack(context.Background(), r); (err == nil) != move.cleared {
				t.Fatal("ack", err)
			}
		})
	}
}

func TestInvalidationRefusalAmbiguityAndCancellationOfferNoReceipt(t *testing.T) {
	for _, mode := range []string{"not-written", "unknown-before", "lost-after", "wrong-readback", "cancel-before", "cancel-after", "foreign-pending"} {
		t.Run(mode, func(t *testing.T) {
			s, store, o := setup(t)
			p := begin(t, s, "op")
			o.out = p.Binding().Unknown()
			if _, err := s.execute(context.Background(), p); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store.saveHook = func(_ context.Context, c delivery.Change) (SaveResult, error) {
				if !c.InvalidateVerification {
					t.Fatal("unknown execution did not request invalidation")
				}
				switch mode {
				case "not-written":
					return SaveResult{Publication: delivery.NotWritten}, nil
				case "unknown-before":
					return SaveResult{Publication: delivery.Unknown}, nil
				case "lost-after":
					out := store.commit(c)
					return out, errors.New("invalidation readback lost")
				case "wrong-readback":
					out := store.commit(c)
					out.Readback.VerificationInvalidated = false
					return out, nil
				case "cancel-after":
					out := store.commit(c)
					cancel()
					return out, nil
				default:
					t.Fatal("unexpected save")
					return SaveResult{}, nil
				}
			}
			if mode == "cancel-before" {
				cancel()
			}
			if mode == "foreign-pending" {
				store.snapshot.Pending.OperationID = fixtureID("new")
			}
			r, err := s.offer(ctx, p.Binding())
			if r != nil || err == nil {
				t.Fatal("uncertain/refused invalidation offered a receipt")
			}
			switch mode {
			case "not-written":
				requireError(t, err, errNotWritten)
				if s.publicationFence {
					t.Fatal("proven invalidation refusal fenced publication")
				}
			case "cancel-before":
				requireError(t, err, context.Canceled)
				if store.saves != 1 {
					t.Fatal("cancelled invalidation saved")
				}
			case "foreign-pending":
				requireError(t, err, errConflict)
				if store.saves != 1 {
					t.Fatal("foreign pending invalidated")
				}
			default:
				requireError(t, err, errFenced)
				saves := store.saves
				_, err = s.offer(context.Background(), p.Binding())
				requireError(t, err, errFenced)
				requireError(t, s.freeze(context.Background()), errFenced)
				if store.saves != saves {
					t.Fatal("unknown invalidation was retried")
				}
			}
		})
	}
}

func TestAlreadyInvalidatedWarningDoesNotSaveAgain(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	o.out = p.Binding().Unknown()
	if _, err := s.execute(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	store.snapshot.VerificationInvalidated = true
	r, err := s.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if store.saves != 1 || r.Retention() != memoryOnly {
		t.Fatal("already confirmed invalidation saved again")
	}
	if err = s.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if !store.snapshot.VerificationInvalidated {
		t.Fatal("ACK cleared invalidation")
	}
}

func TestMalformedRestoredOutcomeRequiresInvalidationBeforeWarning(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	restored, err := newOwner(s.identity, store, o, fixedClock{}, &sync.Mutex{})
	if err != nil {
		t.Fatal(err)
	}
	o.out = completed(p.Binding())
	o.out.WorkspaceID = fixtureID("foreign")
	_, err = restored.observe(context.Background(), p.Binding())
	requireError(t, err, errInvalid)
	r, err := restored.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if r.Outcome().WorkspaceID != fixtureID("workspace") || r.Outcome().Phase != "outcome_unknown" || !store.snapshot.VerificationInvalidated || o.executes != 0 {
		t.Fatal("malformed restored result became trustworthy")
	}
}

func TestLateCancelledExecutionRequiresInvalidationBeforeDelivery(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	o.out = completed(p.Binding())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o.executeHook = cancel
	_, err := s.execute(ctx, p)
	requireError(t, err, context.Canceled)
	r, err := s.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if !store.snapshot.VerificationInvalidated || r.Outcome().Phase != "completed" || r.Retention() != durable {
		t.Fatal("late cancellation lost exact result or required invalidation")
	}
	if err = s.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	requireError(t, s.freeze(context.Background()), errEffectUnsettled)
}

func TestWarningACKRefusesLostInvalidationWithoutAnotherSave(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	o.out = p.Binding().Unknown()
	if _, err := s.execute(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	r, err := s.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	store.snapshot.VerificationInvalidated = false
	store.snapshot.Revision++
	saves := store.saves
	requireError(t, s.ack(context.Background(), r), errConflict)
	if store.saves != saves || store.snapshot.Pending == nil {
		t.Fatal("warning ACK erased pending without confirmed invalidation")
	}
	requireError(t, s.freeze(context.Background()), errEffectUnsettled)
	_, err = s.offer(context.Background(), p.Binding())
	requireError(t, err, errEffectUnsettled)
	if store.saves != saves {
		t.Fatal("retirement freeze allowed invalidation write")
	}
}

func TestBeginRequiresOriginalPreviewGenerationAndIdentity(t *testing.T) {
	for _, mode := range []string{"stale-preview", "changed-during-load", "owner", "profile", "computer", "zero-generation"} {
		t.Run(mode, func(t *testing.T) {
			s, store, o := setup(t)
			original := selected(s, "op")
			switch mode {
			case "stale-preview":
				original.ComputerGeneration = 6
			case "changed-during-load":
				store.loadHook = func(context.Context) { store.snapshot.Current.Generation++ }
			case "owner":
				original.OwnerID = "foreign"
			case "profile":
				original.ProfileID = fixtureID("foreign")
			case "computer":
				original.ComputerID = fixtureID("foreign")
			case "zero-generation":
				original.ComputerGeneration = 0
			}
			permit, err := s.begin(context.Background(), original, request())
			if permit != nil || err == nil || store.saves != 0 || store.snapshot.Pending != nil || o.executes != 0 {
				t.Fatal("original preview silently rebound or dispatched")
			}
			if mode == "stale-preview" || mode == "changed-during-load" {
				requireError(t, err, errConflict)
			} else {
				requireError(t, err, errInvalid)
			}
		})
	}
}

func TestSettingsUUIDContractRejectsIncompatibleIdentityBeforeWrite(t *testing.T) {
	valid := fixtureID("operation")
	for _, malformed := range []string{
		"operation", strings.ToUpper(valid), valid[:14] + "5" + valid[15:], valid[:19] + "7" + valid[20:],
		valid[:8] + "_" + valid[9:], valid + "0", " " + valid,
	} {
		for _, field := range []string{"operation", "profile", "computer", "workspace"} {
			t.Run(field+"/"+malformed, func(t *testing.T) {
				s, store, o := setup(t)
				selection := selected(s, "op")
				r := request()
				switch field {
				case "operation":
					selection.OperationID = malformed
				case "profile":
					selection.ProfileID = malformed
				case "computer":
					selection.ComputerID = malformed
				case "workspace":
					r.WorkspaceID = malformed
				}
				permit, err := s.begin(context.Background(), selection, r)
				requireError(t, err, errInvalid)
				if permit != nil || store.saves != 0 || store.loads != 0 || o.executes != 0 {
					t.Fatal("incompatible Settings identity reached storage/execution")
				}
			})
		}
	}
}

func TestPersistedAndCurrentUUIDContractRefusesInsteadOfEmptyProjection(t *testing.T) {
	for _, field := range []string{"pending-operation", "pending-profile", "pending-workspace", "current-profile", "current-computer", "legacy-backend"} {
		t.Run(field, func(t *testing.T) {
			s, store, o := setup(t)
			p := begin(t, s, "op")
			observer, constructErr := newOwner(s.identity, store, o, fixedClock{}, &sync.Mutex{})
			if constructErr != nil {
				t.Fatal(constructErr)
			}
			switch field {
			case "pending-operation":
				store.snapshot.Pending.OperationID = "legacy-operation"
			case "pending-profile":
				store.snapshot.Pending.ProfileID = "legacy-profile"
			case "pending-workspace":
				store.snapshot.Pending.WorkspaceID = "legacy-workspace"
			case "current-profile":
				store.snapshot.Current.ProfileID = "legacy-profile"
			case "current-computer":
				store.snapshot.Current.ComputerID = "legacy-computer"
			case "legacy-backend":
				store.snapshot.Pending.Backend = ""
			}
			_, err := observer.observe(context.Background(), p.Binding())
			requireError(t, err, errInvalid)
			_, err = observer.begin(context.Background(), selected(observer, "new"), request())
			requireError(t, err, errInvalid)
			if store.saves != 1 || store.snapshot.Pending == nil || o.executes != 0 || o.observes != 0 {
				t.Fatal("incompatible projection became empty pending or reached outcome port")
			}
		})
	}
}

func TestDomainEditValidationStillEnforcesTextAndEditLimits(t *testing.T) {
	for _, mode := range []string{"empty-old", "nul-text", "invalid-utf8", "too-many-edits"} {
		t.Run(mode, func(t *testing.T) {
			s, store, _ := setup(t)
			r := request()
			switch mode {
			case "empty-old":
				r.Operation.Edits[0].OldText = ""
			case "nul-text":
				r.Operation.Edits[0].NewText = "after\x00"
			case "invalid-utf8":
				r.Operation.Edits[0].NewText = string([]byte{0xff})
			case "too-many-edits":
				r.Operation.Edits = make([]state.TextEdit, 257)
				for i := range r.Operation.Edits {
					r.Operation.Edits[i] = state.TextEdit{OldText: "before", NewText: "after"}
				}
			}
			_, err := s.begin(context.Background(), selected(s, "op"), r)
			requireError(t, err, errInvalid)
			if store.saves != 0 || store.loads != 0 {
				t.Fatal("invalid Edit passed the explicit domain mapping")
			}
		})
	}
}
