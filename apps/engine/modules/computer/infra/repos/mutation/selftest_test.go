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

func TestSelfTestCodecAndFreshHistoryPreserveUnknown(t *testing.T) {
	b := domain.SelfTestBinding{Identity: domain.Identity{Scope: domain.ScopeOwnerSettings, OperationID: scratchTestRun, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", ComputerGeneration: 7, Version: 1}
	selection := SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	key, err := selfTestKey(b.Identity)
	if err != nil {
		t.Fatal(err)
	}
	parentKey, _ := recordKey(b.Identity)
	if key == parentKey {
		t.Fatal("self-test collided with scratch key")
	}
	for _, phase := range []domain.Phase{domain.Prepared, domain.OutcomeUnknown, domain.Failed, domain.Completed} {
		var result *domain.SelfTestResult
		switch phase {
		case domain.OutcomeUnknown:
			result = &domain.SelfTestResult{Status: "unknown"}
		case domain.Failed:
			result = &domain.SelfTestResult{Status: "failed", Steps: []domain.SelfTestStep{{Name: "scratch", Status: "fail", Operation: b.Identity.OperationID}}}
		case domain.Completed:
			id := b.Identity.OperationID
			result = &domain.SelfTestResult{Status: "partial", Steps: []domain.SelfTestStep{{Name: "scratch", Status: "pass", Operation: id}, {Name: "write", Status: "pass", Operation: id + "-st1-write"}, {Name: "edit", Status: "pass", Operation: id + "-st1-edit"}, {Name: "mutation read", Status: "pass", Operation: id + "-st1-edit"}, {Name: "cleanup", Status: "pass", Operation: id}, {Name: "shell", Status: "pass", Operation: id + "-st1-quick"}, {Name: "shell cancel", Status: "pass", Operation: id + "-st1-cancel"}, {Name: "workspace reads", Status: "not_tested"}, {Name: "git and hooks", Status: "not_tested"}}}
		}
		original, err := domain.RestoreSelfTest(b, phase, result)
		if err != nil {
			t.Fatal(phase, err)
		}
		raw, err := encodeSelfTest(original)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodeSelfTest(raw)
		if err != nil || got.Binding() != b || got.Phase() != phase {
			t.Fatal("lost original facts", phase, err)
		}
		if _, err := decodeSelfTest(append(bytes.Clone(raw), ' ')); err == nil {
			t.Fatal("noncanonical accepted")
		}
		entries := []settledBytes{{key: key, raw: raw}}
		if _, err := qualifyFreshProcessHistory(entries, selection); err != nil {
			t.Fatal("fresh rejected retained history", phase, err)
		}
		eligible, err := qualifyStagingHistory(entries, selection)
		if err != nil || eligible != (phase == domain.Completed || phase == domain.Failed) {
			t.Fatal("staging classification", phase, eligible, err)
		}
		if _, err := qualifyFreshProcessHistory([]settledBytes{{key: parentKey, raw: raw}}, selection); err == nil {
			t.Fatal("wrong key accepted")
		}
	}
}

func TestSelfTestCodecPreservesVersionTwoInterruptedRead(t *testing.T) {
	b := domain.SelfTestBinding{Identity: domain.Identity{Scope: domain.ScopeOwnerSettings, OperationID: scratchTestRun, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", ComputerGeneration: 7, Version: 2}
	id := b.Identity.OperationID
	result := &domain.SelfTestResult{Status: "unknown", Steps: []domain.SelfTestStep{
		{Name: "scratch", Status: "pass", Operation: id},
		{Name: "write", Status: "pass", Operation: id + "-st2-write"},
		{Name: "edit", Status: "pass", Operation: id + "-st2-edit"},
		{Name: "mutation read", Status: "pass", Operation: id + "-st2-edit"},
		{Name: "catalogue", Status: "unknown", Operation: id + "-st2-catalogue"},
	}}
	original, err := domain.RestoreSelfTest(b, domain.OutcomeUnknown, result)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encodeSelfTest(original)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeSelfTest(raw)
	if err != nil || got.Binding() != b || got.Phase() != domain.OutcomeUnknown || got.Result().Steps[4] != result.Steps[4] {
		t.Fatal("version or interrupted result lost", err)
	}
	key, err := selfTestKey(b.Identity)
	if err != nil {
		t.Fatal(err)
	}
	selection := SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	if _, err := qualifyFreshProcessHistory([]settledBytes{{key: key, raw: raw}}, selection); err != nil {
		t.Fatal("fresh startup rejected retained version two history", err)
	}
	eligible, err := qualifyStagingHistory([]settledBytes{{key: key, raw: raw}}, selection)
	if err != nil || eligible {
		t.Fatal("unknown history admitted as settled", eligible, err)
	}
}

func TestSelfTestCodecPreservesOriginalVersionTwoPartial(t *testing.T) {
	b := domain.SelfTestBinding{Identity: domain.Identity{Scope: domain.ScopeOwnerSettings, OperationID: scratchTestRun, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", ComputerGeneration: 7, Version: 2}
	id := b.Identity.OperationID
	steps := []domain.SelfTestStep{{Name: "scratch", Operation: id}, {Name: "write", Operation: id + "-st2-write"}, {Name: "edit", Operation: id + "-st2-edit"}, {Name: "mutation read", Operation: id + "-st2-edit"}, {Name: "catalogue", Operation: id + "-st2-catalogue"}, {Name: "bootstrap", Operation: id + "-st2-bootstrap"}, {Name: "list", Operation: id + "-st2-list"}, {Name: "read", Operation: id + "-st2-read"}, {Name: "search", Operation: id + "-st2-search"}, {Name: "cleanup", Operation: id}, {Name: "shell", Operation: id + "-st2-quick"}, {Name: "shell cancel", Operation: id + "-st2-cancel"}}
	for i := range steps {
		steps[i].Status = "pass"
	}
	steps = append(steps, domain.SelfTestStep{Name: "git and hooks", Status: "not_tested"})
	original, err := domain.RestoreSelfTest(b, domain.Completed, &domain.SelfTestResult{Status: "partial", Steps: steps})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encodeSelfTest(original)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := decodeSelfTest(raw)
	if err != nil || len(observed.Result().Steps) != 13 {
		t.Fatal("original record not readable", err)
	}
	again, err := encodeSelfTest(observed)
	if err != nil || !bytes.Equal(raw, again) {
		t.Fatal("original record was rewritten", err)
	}
}

func TestSelfTestRepositoryAdmitsOnlyOnceAndPreservesUnknown(t *testing.T) {
	r, disk, _ := fixture()
	b := domain.SelfTestBinding{Identity: domain.Identity{Scope: domain.ScopeOwnerSettings, OperationID: scratchTestRun, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", ComputerGeneration: 7, Version: 1}
	prepared, _ := domain.RestoreSelfTest(b, domain.Prepared, nil)
	results := make(chan repo.SelfTestAdmission, 12)
	errs := make(chan error, 12)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() { result, err := r.AdmitSelfTest(context.Background(), prepared); results <- result; errs <- err })
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	fresh := 0
	for result := range results {
		if result.Status == repo.MutationAdmitted {
			fresh++
		} else if result.Status != repo.MutationExisting {
			t.Fatal("invalid result")
		}
	}
	if fresh != 1 || disk.creates != 1 {
		t.Fatal("multiple admissions", fresh, disk.creates)
	}
	terminal, _ := domain.RestoreSelfTest(b, domain.OutcomeUnknown, &domain.SelfTestResult{Status: "unknown"})
	if err := r.SaveSelfTest(context.Background(), terminal); err != nil {
		t.Fatal(err)
	}
	observer := newRepository(disk)
	out, err := observer.AdmitSelfTest(context.Background(), prepared)
	if err != nil || out.Status != repo.MutationExisting || out.Record.Phase() != domain.OutcomeUnknown || disk.creates != 1 {
		t.Fatal("unknown replayed", out, err)
	}
	if err := observer.SaveSelfTest(context.Background(), terminal); err == nil {
		t.Fatal("terminal rewritten")
	}
	changed := b
	changed.WorkspaceID = "other"
	other, _ := domain.RestoreSelfTest(changed, domain.Prepared, nil)
	if _, err := observer.AdmitSelfTest(context.Background(), other); err == nil {
		t.Fatal("identity rebound")
	}
}

func TestSelfTestRepositoryLostAdmissionAndSaveFenceWriter(t *testing.T) {
	for _, mode := range []string{"admission", "save"} {
		t.Run(mode, func(t *testing.T) {
			r, disk, _ := fixture()
			b := domain.SelfTestBinding{Identity: domain.Identity{Scope: domain.ScopeOwnerSettings, OperationID: scratchTestRun, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", ComputerGeneration: 7, Version: 1}
			prepared, _ := domain.RestoreSelfTest(b, domain.Prepared, nil)
			if mode == "admission" {
				disk.createErr, disk.visibleBeforeError = errors.New("lost admission"), true
				if _, err := r.AdmitSelfTest(context.Background(), prepared); err == nil || !r.fenced {
					t.Fatal("lost admission acknowledged")
				}
				disk.createErr = nil
				out, err := newRepository(disk).AdmitSelfTest(context.Background(), prepared)
				if err != nil || out.Status != repo.MutationExisting || out.Record.Phase() != domain.Prepared || disk.creates != 1 {
					t.Fatal("lost admission repeated", out, err)
				}
				return
			}
			if _, err := r.AdmitSelfTest(context.Background(), prepared); err != nil {
				t.Fatal(err)
			}
			terminal, _ := domain.RestoreSelfTest(b, domain.OutcomeUnknown, &domain.SelfTestResult{Status: "unknown"})
			disk.replaceErr, disk.visibleBeforeError = errors.New("lost save"), true
			if err := r.SaveSelfTest(context.Background(), terminal); err == nil || !r.fenced {
				t.Fatal("lost save acknowledged")
			}
			if _, err := r.LoadSelfTest(context.Background(), b); err == nil {
				t.Fatal("fenced writer accepted observation")
			}
			if err := r.SaveSelfTest(context.Background(), terminal); err == nil || disk.replaces != 1 {
				t.Fatal("lost save repeated")
			}
		})
	}
}
