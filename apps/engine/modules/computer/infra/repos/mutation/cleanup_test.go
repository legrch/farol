package mutation

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func cleanupFixture(t *testing.T) (*Repository, *memory, *domain.State, *domain.ScratchCleanupState) {
	t.Helper()
	r, disk, _ := ownerFixture(t)
	creation := scratchPrepared(t)
	admitted(t, r, creation)
	creation = scratchCompleted(t, creation)
	if err := r.Save(context.Background(), creation); err != nil {
		t.Fatal(err)
	}
	cleanup, err := domain.NewScratchCleanup(creation)
	if err != nil {
		t.Fatal(err)
	}
	return r, disk, creation, cleanup
}

func TestScratchCleanupRepositoryRequiresExactDurableParent(t *testing.T) {
	r, disk, creation, cleanup := cleanupFixture(t)
	ctx := context.Background()
	parentKey, _ := recordKey(creation.Binding().Identity)
	original := bytes.Clone(disk.files[parentKey])
	delete(disk.files, parentKey)
	if out, err := r.AdmitScratchCleanup(ctx, cleanup); err == nil || out.Record != nil || disk.creates != 1 {
		t.Fatal("missing parent admitted", out, err)
	}
	prepared, _ := domain.NewPrepared(creation.Binding())
	disk.files[parentKey], _ = encode(prepared)
	if out, err := r.AdmitScratchCleanup(ctx, cleanup); err == nil || out.Record != nil || disk.creates != 1 {
		t.Fatal("unfinished parent admitted", out, err)
	}
	other := *creation.Receipt()
	other.Directory.Inode = "42"
	crossed, _ := domain.Restore(creation.Binding(), domain.Completed, &other, nil)
	disk.files[parentKey], _ = encode(crossed)
	if out, err := r.AdmitScratchCleanup(ctx, cleanup); err == nil || out.Record != nil || disk.creates != 1 {
		t.Fatal("crossed parent admitted", out, err)
	}
	disk.files[parentKey] = original
	if out, err := r.AdmitScratchCleanup(ctx, cleanup); err != nil || out.Status != repo.MutationAdmitted || out.Record == nil || !bytes.Equal(disk.files[parentKey], original) {
		t.Fatal("original parent admission failed", out, err)
	}
}

func TestScratchCleanupRepositoryOneAttemptAndUnknownSurvivesReopen(t *testing.T) {
	r, disk, creation, cleanup := cleanupFixture(t)
	ctx := context.Background()
	parentKey, _ := recordKey(creation.Binding().Identity)
	before := bytes.Clone(disk.files[parentKey])
	results := make(chan ScratchCleanupAdmission, 16)
	errs := make(chan error, 16)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() { out, err := r.AdmitScratchCleanup(ctx, cleanup); results <- out; errs <- err })
	}
	wg.Wait()
	close(results)
	close(errs)
	fresh := 0
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for out := range results {
		if out.Record == nil {
			t.Fatal("admission lost original record")
		}
		if out.Status == repo.MutationAdmitted {
			fresh++
		} else if out.Status != repo.MutationExisting {
			t.Fatal("unexpected admission", out.Status)
		}
	}
	if fresh != 1 || disk.creates != 2 {
		t.Fatal("duplicate cleanup admission", fresh, disk.creates)
	}
	unknown, _ := domain.RestoreScratchCleanup(cleanup.Binding(), domain.OutcomeUnknown, &domain.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"})
	if err := r.SaveScratchCleanup(ctx, unknown); err != nil {
		t.Fatal(err)
	}
	observer := newRepository(disk)
	out, err := observer.AdmitScratchCleanup(ctx, cleanup)
	if err != nil || out.Status != repo.MutationExisting || out.Record == nil || out.Record.Phase() != domain.OutcomeUnknown || !bytes.Equal(before, disk.files[parentKey]) {
		t.Fatal("reopen changed original or admitted retry", out, err)
	}
	completed, _ := domain.RestoreScratchCleanup(cleanup.Binding(), domain.Completed, nil)
	if err := observer.SaveScratchCleanup(ctx, completed); err == nil {
		t.Fatal("unknown cleanup was upgraded")
	}
}

func TestScratchCleanupRepositoryLostSaveFencesOriginalWriter(t *testing.T) {
	r, disk, _, cleanup := cleanupFixture(t)
	ctx := context.Background()
	if out, err := r.AdmitScratchCleanup(ctx, cleanup); err != nil || out.Status != repo.MutationAdmitted {
		t.Fatal(out, err)
	}
	completed, _ := domain.RestoreScratchCleanup(cleanup.Binding(), domain.Completed, nil)
	disk.replaceErr, disk.visibleBeforeError = errors.New("lost acknowledgement"), true
	if err := r.SaveScratchCleanup(ctx, completed); err == nil || !r.fenced {
		t.Fatal("lost save acknowledged")
	}
	if _, err := r.LoadScratchCleanup(ctx, cleanup.Binding()); err == nil {
		t.Fatal("fenced writer promoted visible bytes")
	}
	if err := r.SaveScratchCleanup(ctx, completed); err == nil || disk.replaces != 2 {
		t.Fatal("lost save retried", err, disk.replaces)
	}
}

func TestScratchCleanupRepositoryLostAdmissionNeverMintsAnotherAttempt(t *testing.T) {
	r, disk, _, cleanup := cleanupFixture(t)
	disk.createErr, disk.visibleBeforeError = errors.New("lost acknowledgement"), true
	if out, err := r.AdmitScratchCleanup(context.Background(), cleanup); err == nil || out.Record != nil || !r.fenced {
		t.Fatal("lost admission acknowledged", out, err)
	}
	observer := newRepository(disk)
	disk.createErr = nil
	out, err := observer.AdmitScratchCleanup(context.Background(), cleanup)
	if err != nil || out.Status != repo.MutationExisting || out.Record == nil || out.Record.Phase() != domain.Prepared || disk.creates != 2 {
		t.Fatal("reopen minted replacement cleanup", out, err, disk.creates)
	}
}

func TestScratchCleanupRepositoryParentChangeDuringAdmissionIsUnknown(t *testing.T) {
	r, disk, creation, cleanup := cleanupFixture(t)
	parentKey, _ := recordKey(creation.Binding().Identity)
	disk.afterCreate = func() { delete(disk.files, parentKey) }
	if out, err := r.AdmitScratchCleanup(context.Background(), cleanup); err == nil || out.Record != nil || !r.fenced {
		t.Fatal("changed parent was acknowledged", out, err)
	}
	if out, err := r.AdmitScratchCleanup(context.Background(), cleanup); err == nil || out.Record != nil || disk.creates != 2 {
		t.Fatal("uncertain admission repeated", out, err)
	}
}

func TestScratchCleanupCodecRetainsExactParentAndUnknown(t *testing.T) {
	creation := scratchCompleted(t, scratchPrepared(t))
	prepared, err := domain.NewScratchCleanup(creation)
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []domain.Phase{domain.Prepared, domain.Completed, domain.Failed, domain.OutcomeUnknown} {
		var f *domain.Failure
		if phase == domain.Failed {
			f = &domain.Failure{Code: "WORKSPACE_MUTATION_CONFLICT", Source: "native-workspace"}
		}
		if phase == domain.OutcomeUnknown {
			f = &domain.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}
		}
		original, err := domain.RestoreScratchCleanup(prepared.Binding(), phase, f)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := encodeScratchCleanup(original)
		if err != nil || !bytes.Contains(raw, []byte(`"schemaVersion":8`)) {
			t.Fatal("cleanup envelope", err)
		}
		got, err := decodeScratchCleanup(raw)
		if err != nil || got.Binding() != original.Binding() || got.Phase() != phase || (f == nil) != (got.Failure() == nil) {
			t.Fatal("cleanup facts lost", phase, err)
		}
		if f != nil && *got.Failure() != *f {
			t.Fatal("failure changed", phase)
		}
		if _, err := decodeScratchCleanup(append(bytes.Clone(raw), ' ')); err == nil {
			t.Fatal("noncanonical record accepted")
		}
		if _, err := decodeScratchCleanup(bytes.Replace(raw, []byte(`"expectedInventory":[]`), []byte(`"expectedInventory":["other"]`), 1)); err == nil {
			t.Fatal("foreign inventory accepted")
		}
	}
}

func TestScratchCleanupFreshInventoryRequiresOriginalParent(t *testing.T) {
	creation := scratchCompleted(t, scratchPrepared(t))
	cleanup, err := domain.NewScratchCleanup(creation)
	if err != nil {
		t.Fatal(err)
	}
	parentKey, _ := recordKey(creation.Binding().Identity)
	cleanupKey, _ := scratchCleanupKey(creation.Binding().Identity)
	parent, _ := encode(creation)
	selection := SettledSelection{OwnerID: creation.Binding().Identity.OwnerID, ProfileID: creation.Binding().Identity.ProfileID, ComputerID: creation.Binding().Identity.ComputerID}
	for _, phase := range []domain.Phase{domain.Prepared, domain.Completed, domain.Failed, domain.OutcomeUnknown} {
		var f *domain.Failure
		if phase == domain.Failed {
			f = &domain.Failure{Code: "WORKSPACE_MUTATION_CONFLICT", Source: "native-workspace"}
		}
		if phase == domain.OutcomeUnknown {
			f = &domain.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}
		}
		state, _ := domain.RestoreScratchCleanup(cleanup.Binding(), phase, f)
		raw, _ := encodeScratchCleanup(state)
		child := settledBytes{key: cleanupKey, raw: raw}
		entries := []settledBytes{{key: parentKey, raw: parent}, child}
		unknown, err := qualifyFreshProcessHistory(entries, selection)
		if err != nil || unknown {
			t.Fatal("fresh cleanup classification", phase, unknown, err)
		}
		reversed, err := qualifyFreshProcessHistory([]settledBytes{child, {key: parentKey, raw: parent}}, selection)
		if err != nil || reversed != unknown {
			t.Fatal("inventory order changed cleanup classification", phase, err)
		}
		eligible, err := qualifyStagingHistory(entries, selection)
		if err != nil || eligible != (phase == domain.Completed || phase == domain.Failed) {
			t.Fatal("staging cleanup classification", phase, eligible, err)
		}
		if _, err := qualifyFreshProcessHistory([]settledBytes{child}, selection); err == nil {
			t.Fatal("cleanup without original creation accepted", phase)
		}
		unfinished, _ := encode(scratchPrepared(t))
		if _, err := qualifyFreshProcessHistory([]settledBytes{{key: parentKey, raw: unfinished}, child}, selection); err == nil {
			t.Fatal("cleanup with unfinished original creation accepted", phase)
		}
		if _, err := qualifyFreshProcessHistory([]settledBytes{{key: parentKey, raw: parent}, child, child}, selection); err == nil {
			t.Fatal("duplicate cleanup key accepted", phase)
		}
		changed := cleanup.Binding()
		changed.Directory.Inode = "77"
		wrong, _ := domain.RestoreScratchCleanup(changed, phase, f)
		wrongRaw, _ := encodeScratchCleanup(wrong)
		if _, err := qualifyFreshProcessHistory([]settledBytes{{key: parentKey, raw: parent}, {key: cleanupKey, raw: wrongRaw}}, selection); err == nil {
			t.Fatal("cleanup with crossed native identity accepted", phase)
		}
	}
}

func TestScratchCleanupKeyCannotBeChosenByOrdinaryOwnerOperation(t *testing.T) {
	creation := scratchPrepared(t).Binding().Identity
	key, err := scratchCleanupKey(creation)
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{creation.OperationID, "selftest-cleanup:" + creation.OperationID, "owner-selftest-cleanup-v1"} {
		other := creation
		other.OperationID = operation
		ordinary, err := recordKey(other)
		if err != nil || ordinary == key {
			t.Fatal("ordinary owner key collided with cleanup", operation, err)
		}
	}
	repeated, err := scratchCleanupKey(creation)
	if err != nil || repeated != key {
		t.Fatal("same creation produced another cleanup key", err)
	}
	creation.Scope = domain.ScopeConnector
	if _, err := scratchCleanupKey(creation); err == nil {
		t.Fatal("connector identity accepted as owner cleanup")
	}
}
