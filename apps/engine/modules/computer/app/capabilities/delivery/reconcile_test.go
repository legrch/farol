package delivery

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestRestoredPendingObserverOnlyAndOriginalGeneration(t *testing.T) {
	original, store, o := setup(t)
	p := begin(t, original, "op")
	restored, err := newOwner(original.identity, store, o, fixedClock{})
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
	_, err = restored.execute(context.Background(), p, reserved(p))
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

func TestRestoredMissingRecordUnknownNotAdmissionProof(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	restored, err := newOwner(s.identity, store, o, fixedClock{})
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
	restored, err := newOwner(s.identity, store, o, fixedClock{})
	if err != nil {
		t.Fatal(err)
	}
	o.out = &mutation.Outcome{OperationID: fixtureID("op"), WorkspaceID: fixtureID("workspace"), ComputerGeneration: 7, Phase: "prepared", Publication: "durable"}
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
				o.out.Failure = &mutation.OutcomeFailure{Code: "WORKSPACE_EDIT_NO_MATCH", Source: "native-workspace"}
			}
			_, err := s.execute(context.Background(), p, reserved(p))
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

func TestMalformedRestoredOutcomeRequiresInvalidationBeforeWarning(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	restored, err := newOwner(s.identity, store, o, fixedClock{})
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
	_, err := s.execute(ctx, p, reserved(p))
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

func TestPersistedAndCurrentUUIDContractRefusesInsteadOfEmptyProjection(t *testing.T) {
	for _, field := range []string{"pending-operation", "pending-profile", "pending-workspace", "current-profile", "current-computer", "legacy-backend"} {
		t.Run(field, func(t *testing.T) {
			s, store, o := setup(t)
			p := begin(t, s, "op")
			observer, constructErr := newOwner(s.identity, store, o, fixedClock{})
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
