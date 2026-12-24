package mutation

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// The byte store is injected and has no native filesystem side effects.
func TestScratchFileCleanupRepositoryBindsBothOriginalsAndKeepsUnknown(t *testing.T) {
	creation, file, inventory := fileCleanupFixture(t)
	r, disk, _ := fixture()
	parentKey, _ := recordKey(creation.Binding().Identity)
	fileKey, _ := recordKey(file.Binding().Identity)
	parentRaw, _ := encode(creation)
	fileRaw, _ := encode(file)
	disk.files[parentKey], disk.files[fileKey] = bytes.Clone(parentRaw), bytes.Clone(fileRaw)
	cleanup, err := domain.RestoreScratchFileCleanup(*inventory, domain.Prepared, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	delete(disk.files, fileKey)
	if out, err := r.AdmitScratchFileCleanup(ctx, cleanup); err == nil || out.Record != nil || disk.creates != 0 {
		t.Fatal("missing file terminal admitted")
	}
	prepared, _ := domain.NewPrepared(file.Binding())
	disk.files[fileKey], _ = encode(prepared)
	if out, err := r.AdmitScratchFileCleanup(ctx, cleanup); err == nil || out.Record != nil || disk.creates != 0 {
		t.Fatal("prepared file admitted")
	}
	disk.files[fileKey] = bytes.Clone(fileRaw)
	if out, err := r.AdmitScratchFileCleanup(ctx, cleanup); err != nil || out.Status != repo.MutationAdmitted {
		t.Fatal("admission", out, err)
	}
	unknown, _ := domain.RestoreScratchFileCleanup(*inventory, domain.OutcomeUnknown, &domain.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"})
	if err := r.SaveScratchFileCleanup(ctx, unknown); err != nil {
		t.Fatal(err)
	}
	observer := newRepository(disk)
	out, err := observer.AdmitScratchFileCleanup(ctx, cleanup)
	if err != nil || out.Status != repo.MutationExisting || out.Record.Phase() != domain.OutcomeUnknown || disk.creates != 1 {
		t.Fatal("unknown was retried", out, err)
	}
	completed, _ := domain.RestoreScratchFileCleanup(*inventory, domain.Completed, nil)
	if observer.SaveScratchFileCleanup(ctx, completed) == nil {
		t.Fatal("unknown overwritten")
	}
	if !bytes.Equal(disk.files[parentKey], parentRaw) || !bytes.Equal(disk.files[fileKey], fileRaw) {
		t.Fatal("original history changed")
	}
}

func TestScratchFileCleanupRepositoryLostAdmissionFencesWriter(t *testing.T) {
	creation, file, inventory := fileCleanupFixture(t)
	r, disk, _ := fixture()
	parentKey, _ := recordKey(creation.Binding().Identity)
	fileKey, _ := recordKey(file.Binding().Identity)
	disk.files[parentKey], _ = encode(creation)
	disk.files[fileKey], _ = encode(file)
	cleanup, _ := domain.RestoreScratchFileCleanup(*inventory, domain.Prepared, nil)
	disk.createErr, disk.visibleBeforeError = errors.New("lost acknowledgement"), true
	if out, err := r.AdmitScratchFileCleanup(context.Background(), cleanup); err == nil || out.Record != nil || !r.fenced {
		t.Fatal("lost admission acknowledged")
	}
	disk.createErr = nil
	observer := newRepository(disk)
	out, err := observer.AdmitScratchFileCleanup(context.Background(), cleanup)
	if err != nil || out.Status != repo.MutationExisting || out.Record.Phase() != domain.Prepared || disk.creates != 1 {
		t.Fatal("lost attempt was re-admitted", out, err)
	}
}

func TestScratchFileCleanupRepositoryFencesLostSaveAndParentChange(t *testing.T) {
	for _, mode := range []string{"lost save", "changed parent during admission"} {
		t.Run(mode, func(t *testing.T) {
			creation, file, inventory := fileCleanupFixture(t)
			r, disk, _ := fixture()
			parentKey, _ := recordKey(creation.Binding().Identity)
			fileKey, _ := recordKey(file.Binding().Identity)
			disk.files[parentKey], _ = encode(creation)
			disk.files[fileKey], _ = encode(file)
			cleanup, _ := domain.RestoreScratchFileCleanup(*inventory, domain.Prepared, nil)
			if mode == "changed parent during admission" {
				disk.afterCreate = func() { delete(disk.files, fileKey) }
				if out, err := r.AdmitScratchFileCleanup(context.Background(), cleanup); err == nil || out.Record != nil || !r.fenced {
					t.Fatal("changed parent admitted")
				}
				return
			}
			if _, err := r.AdmitScratchFileCleanup(context.Background(), cleanup); err != nil {
				t.Fatal(err)
			}
			terminal, _ := domain.RestoreScratchFileCleanup(*inventory, domain.Completed, nil)
			disk.replaceErr, disk.visibleBeforeError = errors.New("lost acknowledgement"), true
			if err := r.SaveScratchFileCleanup(context.Background(), terminal); err == nil || !r.fenced {
				t.Fatal("lost terminal acknowledged")
			}
			if _, err := r.LoadScratchFileCleanup(context.Background(), *inventory); err == nil {
				t.Fatal("fenced writer allowed observation")
			}
			if err := r.SaveScratchFileCleanup(context.Background(), terminal); err == nil || disk.replaces != 1 {
				t.Fatal("lost terminal retried")
			}
		})
	}
}

func fileCleanupFixture(t *testing.T) (*domain.State, *domain.State, *domain.ScratchFileInventory) {
	t.Helper()
	creation := scratchCompleted(t, scratchPrepared(t))
	_, _, base := connectorV3Fixture(t)
	b := base.Binding()
	b.RelativePath = creation.Binding().RelativePath + "/check.txt"
	prepared, err := domain.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	file, err := prepared.Complete(domain.Receipt{Operation: domain.WriteKind, RelativePath: b.RelativePath, AfterSHA256: strings.Repeat("b", 64)})
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := domain.NewScratchFileInventory(creation, file, domain.DirectoryIdentity{Device: "7", Inode: "40"})
	if err != nil {
		t.Fatal(err)
	}
	return creation, file, inventory
}

func TestScratchFileCleanupCodecPreservesInventoryAndUnknown(t *testing.T) {
	_, _, inventory := fileCleanupFixture(t)
	for _, phase := range []domain.Phase{domain.Prepared, domain.Completed, domain.Failed, domain.OutcomeUnknown} {
		var f *domain.Failure
		if phase == domain.Failed {
			f = &domain.Failure{Code: "WORKSPACE_MUTATION_CONFLICT", Source: "native-workspace"}
		}
		if phase == domain.OutcomeUnknown {
			f = &domain.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}
		}
		original, err := domain.RestoreScratchFileCleanup(*inventory, phase, f)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := encodeScratchFileCleanup(original)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodeScratchFileCleanup(raw)
		if err != nil || got.Inventory() != *inventory || got.Phase() != phase || (f == nil) != (got.Failure() == nil) {
			t.Fatal("lost cleanup evidence", phase, err)
		}
		if f != nil && *got.Failure() != *f {
			t.Fatal("changed failure")
		}
		if _, err := decodeScratchFileCleanup(append(bytes.Clone(raw), ' ')); err == nil {
			t.Fatal("noncanonical accepted")
		}
		if _, err := decodeScratchFileCleanup(bytes.Replace(raw, []byte(`"sha256":"`+strings.Repeat("b", 64)+`"`), []byte(`"sha256":"bad"`), 1)); err == nil {
			t.Fatal("invalid hash accepted")
		}
	}
}

func TestScratchFileCleanupFreshRequiresBothOriginals(t *testing.T) {
	creation, file, inventory := fileCleanupFixture(t)
	creationKey, _ := recordKey(creation.Binding().Identity)
	fileKey, _ := recordKey(file.Binding().Identity)
	cleanupKey, _ := scratchCleanupKey(creation.Binding().Identity)
	creationRaw, _ := encode(creation)
	fileRaw, _ := encode(file)
	selection := SettledSelection{OwnerID: creation.Binding().Identity.OwnerID, ProfileID: creation.Binding().Identity.ProfileID, ComputerID: creation.Binding().Identity.ComputerID}
	for _, phase := range []domain.Phase{domain.Prepared, domain.Completed, domain.Failed, domain.OutcomeUnknown} {
		var f *domain.Failure
		if phase == domain.Failed {
			f = &domain.Failure{Code: "WORKSPACE_MUTATION_CONFLICT", Source: "native-workspace"}
		}
		if phase == domain.OutcomeUnknown {
			f = &domain.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}
		}
		cleanup, err := domain.RestoreScratchFileCleanup(*inventory, phase, f)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := encodeScratchFileCleanup(cleanup)
		if err != nil {
			t.Fatal(err)
		}
		parent := settledBytes{key: creationKey, raw: creationRaw}
		fileEntry := settledBytes{key: fileKey, raw: fileRaw}
		child := settledBytes{key: cleanupKey, raw: raw}
		entries := []settledBytes{child, fileEntry, parent}
		if unknown, err := qualifyFreshProcessHistory(entries, selection); err != nil || unknown {
			t.Fatal("fresh refused history", phase, err)
		}
		eligible, err := qualifyStagingHistory(entries, selection)
		if err != nil || eligible != (phase == domain.Completed || phase == domain.Failed) {
			t.Fatal("wrong staging classification", phase, eligible, err)
		}
		for _, missing := range [][]settledBytes{{child, parent}, {child, fileEntry}} {
			if _, err := qualifyFreshProcessHistory(missing, selection); err == nil {
				t.Fatal("missing parent accepted", phase)
			}
		}
		changed := *inventory
		changed.SHA256 = strings.Repeat("c", 64)
		crossed, _ := domain.RestoreScratchFileCleanup(changed, phase, f)
		crossedRaw, _ := encodeScratchFileCleanup(crossed)
		if _, err := qualifyFreshProcessHistory([]settledBytes{parent, fileEntry, {key: cleanupKey, raw: crossedRaw}}, selection); err == nil {
			t.Fatal("crossed receipt accepted", phase)
		}
	}
}
