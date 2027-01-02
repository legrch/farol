package mutation

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

func TestConcurrentExactKeyHasOneFreshPermit(t *testing.T) {
	r, m, s := fixture()
	statuses := make(chan repoport.MutationAdmissionStatus, 24)
	errs := make(chan error, 24)
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() { a, err := r.AdmitMutation(context.Background(), s); statuses <- a.Status; errs <- err })
	}
	wg.Wait()
	close(statuses)
	close(errs)
	fresh := 0
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for status := range statuses {
		if status == repoport.MutationAdmitted {
			fresh++
		} else if status != repoport.MutationExisting {
			t.Fatal(status)
		}
	}
	if fresh != 1 || m.creates != 1 {
		t.Fatalf("fresh=%d writes=%d", fresh, m.creates)
	}
}

func TestUncertainAdmitFencesBeforeAndAfterVisibility(t *testing.T) {
	for _, visible := range []bool{false, true} {
		t.Run(map[bool]string{
			false: "before",
			true:  "after",
		}[visible], func(t *testing.T) {
			r, m, s := fixture()
			m.createErr = errors.New("lost ack")
			m.visibleBeforeError = visible
			a, err := r.AdmitMutation(context.Background(), s)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if a.Record != nil || a.Status != "" {
				t.Fatal("unknown returned permit")
			}
			_, err = r.AdmitMutation(context.Background(), s)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			_, err = r.LoadMutation(context.Background(), s.Binding().Identity)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			err = r.SaveMutation(context.Background(), completed(t, s))
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if m.creates != 1 || m.replaces != 0 {
				t.Fatal("unknown retried")
			}
		})
	}
}

func TestRacingCreateAlwaysReturnsExistingOrUnknown(t *testing.T) {
	for _, visible := range []bool{true, false} {
		r, m, s := fixture()
		m.createErr = errExists
		m.visibleBeforeError = visible
		a, err := r.AdmitMutation(context.Background(), s)
		if visible {
			if err != nil || a.Status != repoport.MutationExisting || a.Record == nil {
				t.Fatal("race became fresh permit")
			}
		} else {
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if a.Record != nil || !r.fenced {
				t.Fatal("missing race acknowledgement admitted")
			}
		}
		if m.creates != 1 {
			t.Fatal("raced create repeated")
		}
	}
}

func TestEEXISTMissingObservationCannotBecomeFreshPermit(t *testing.T) {
	r, m, s := fixture()
	key, err := recordKey(s.Binding().Identity)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encode(s)
	if err != nil {
		t.Fatal(err)
	}
	m.createErr = errExists
	m.afterRead = func() {
		if m.reads == 2 {
			// The EEXIST observation has already captured nil. The matching Prepared
			// appears only after that read, so a later read must never mint a permit.
			m.files[key] = bytes.Clone(raw)
		}
	}
	a, err := r.AdmitMutation(context.Background(), s)
	if err == nil || a.Status != "" || a.Record != nil {
		t.Fatalf("EEXIST with missing observation returned status=%q record=%v err=%v reads=%d", a.Status, a.Record != nil, err, m.reads)
	}
	code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if !r.fenced || m.reads != 2 || m.creates != 1 || m.replaces != 0 {
		t.Fatalf("unsettled EEXIST fell through: fenced=%v reads=%d creates=%d replaces=%d", r.fenced, m.reads, m.creates, m.replaces)
	}
	reads, checks := m.reads, m.checks
	_, err = r.AdmitMutation(context.Background(), s)
	code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	_, err = r.LoadMutation(context.Background(), s.Binding().Identity)
	code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	code(t, r.SaveMutation(context.Background(), completed(t, s)), "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if m.reads != reads || m.checks != checks || m.creates != 1 || m.replaces != 0 {
		t.Fatal("fenced EEXIST performed another observation or publication")
	}
}
