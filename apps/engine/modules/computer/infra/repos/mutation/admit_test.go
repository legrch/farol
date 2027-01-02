package mutation

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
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
		m.createErr = fault.ErrExists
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
	key, err := document.RecordKey(s.Binding().Identity)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := document.Encode(s)
	if err != nil {
		t.Fatal(err)
	}
	m.createErr = fault.ErrExists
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

func TestConnectorV3SameKeyChangedOriginPublishesNothing(t *testing.T) {
	for name, change := range map[string]func(*mutation.Binding){
		"build":                func(b *mutation.Binding) { b.Connector.BuildID += "2" },
		"backend":              func(b *mutation.Binding) { b.Connector.BackendGeneration += "2" },
		"runtime":              func(b *mutation.Binding) { b.Connector.RuntimeID += "2" },
		"connector-generation": func(b *mutation.Binding) { b.Connector.ConnectorGeneration++ },
		"session":              func(b *mutation.Binding) { b.Connector.SessionID += "2" },
		"task":                 func(b *mutation.Binding) { b.Connector.TaskID += "2" },
		"participant":          func(b *mutation.Binding) { b.Connector.ParticipantID += "2" },
		"turn":                 func(b *mutation.Binding) { b.Connector.TurnID += "2" },
		"call":                 func(b *mutation.Binding) { b.Connector.CallID += "2" },
		"epoch":                func(b *mutation.Binding) { b.Connector.TaskEpoch++ },
		"generation":           func(b *mutation.Binding) { b.Connector.Generation++ },
		"operation":            func(b *mutation.Binding) { b.Connector.Operation = mutation.EditKind },
	} {
		t.Run(name, func(t *testing.T) {
			r, m, s := connectorV3Fixture(t)
			admitted(t, r, s)
			key, err := document.RecordKey(s.Binding().Identity)
			if err != nil {
				t.Fatal(err)
			}
			previous := bytes.Clone(m.files[key])
			creates, replaces := m.creates, m.replaces
			b := s.Binding()
			change(&b)
			changed, err := mutation.NewPrepared(b)
			if err != nil {
				t.Fatal(err)
			}
			changedKey, err := document.RecordKey(changed.Binding().Identity)
			if err != nil || changedKey != key {
				t.Fatal("origin acquired another key", err)
			}
			a, err := r.AdmitMutation(context.Background(), changed)
			if err != nil || a.Status != repoport.MutationExisting || a.Record == nil || a.Record.Binding() != s.Binding() || a.Record.Phase() != mutation.Prepared {
				t.Fatal("changed origin admitted or replaced existing record", err)
			}
			recovery, err := a.Record.Recover(b)
			var conflict *domain.AuthorityFailure
			if recovery != nil || !errors.As(err, &conflict) || conflict.Code != "COMPUTER_MUTATION_OPERATION_CONFLICT" || conflict.Source != "operation-store" || conflict.Retry != "never" {
				t.Fatal("changed origin accepted in recovery", err)
			}
			receipt := mutation.Receipt{
				Operation:    b.Connector.Operation,
				RelativePath: b.RelativePath,
				Bytes:        12,
				AfterSHA256:  strings.Repeat("b", 64),
			}
			if receipt.Operation == mutation.EditKind {
				receipt.Replacements = 1
			}
			terminal, err := changed.Complete(receipt)
			if err != nil {
				t.Fatal(err)
			}
			code(t, r.SaveMutation(context.Background(), terminal), "WORKSPACE_MUTATION_BINDING_MISMATCH")
			loaded, err := r.LoadMutation(context.Background(), b.Identity)
			if err != nil || loaded == nil || loaded.Binding() != s.Binding() {
				t.Fatal("original origin lost", err)
			}
			if m.creates != creates || m.replaces != replaces || len(m.files) != 1 || !bytes.Equal(previous, m.files[key]) || r.fenced {
				t.Fatal("origin conflict published, repaired or fenced storage")
			}
		})
	}
}

func TestOwnerRepositoryChangedBindingIsExistingConflictWithoutPublication(t *testing.T) {
	for _, phase := range []mutation.Phase{mutation.Prepared, mutation.Completed, mutation.Failed, mutation.OutcomeUnknown} {
		t.Run(string(phase), func(t *testing.T) {
			r, m, s := ownerFixture(t)
			ctx := context.Background()
			admitted(t, r, s)
			stored := s
			var err error
			switch phase {
			case mutation.Completed:
				stored = completed(t, s)
			case mutation.Failed:
				stored, err = s.Refuse(mutation.Failure{
					Code:   "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
					Source: "authority-store",
				})
			case mutation.OutcomeUnknown:
				stored, err = s.Refuse(mutation.Failure{
					Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
					Source: "operation-store",
				})
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = r.SaveMutation(ctx, stored); err != nil {
				t.Fatal(err)
			}
			key, err := document.RecordKey(s.Binding().Identity)
			if err != nil {
				t.Fatal(err)
			}
			before := bytes.Clone(m.files[key])
			creates, replaces := m.creates, m.replaces
			for name, change := range map[string]func(*mutation.Binding){
				"generation":      func(b *mutation.Binding) { b.ComputerGeneration++ },
				"zero-generation": func(b *mutation.Binding) { b.ComputerGeneration = 0 },
				"workspace":       func(b *mutation.Binding) { b.WorkspaceID = "other" },
				"digest":          func(b *mutation.Binding) { b.RequestDigest = strings.Repeat("c", 64) },
			} {
				t.Run(name, func(t *testing.T) {
					b := s.Binding()
					change(&b)
					next, err := mutation.NewPrepared(b)
					if err != nil {
						t.Fatal(err)
					}
					a, err := r.AdmitMutation(ctx, next)
					if err != nil || a.Status != repoport.MutationExisting || a.Record == nil || a.Record.Binding() != s.Binding() || a.Record.Phase() != phase {
						t.Fatalf("changed binding minted permit/lost existing fact: %#v %v", a, err)
					}
					out, err := a.Record.Recover(b)
					var classified *domain.AuthorityFailure
					if out != nil || !errors.As(err, &classified) || classified.Code != "COMPUTER_MUTATION_OPERATION_CONFLICT" || classified.Source != "operation-store" {
						t.Fatalf("changed binding did not conflict: %v %v", out, err)
					}
					code(t, r.SaveMutation(ctx, completed(t, next)), "WORKSPACE_MUTATION_BINDING_MISMATCH")
					if m.creates != creates || m.replaces != replaces || !bytes.Equal(m.files[key], before) || r.fenced {
						t.Fatal("binding conflict changed publication/storage state")
					}
				})
			}
			// A new injected observer sees the same original binding. This is not
			// native reopen/restart qualification and never permits effects.
			observer := newRepository(m)
			a, err := observer.AdmitMutation(ctx, s)
			if err != nil || a.Status != repoport.MutationExisting || a.Record.Binding() != stored.Binding() || a.Record.Phase() != phase {
				t.Fatal("owner observer acquired execution", err)
			}
			loaded, err := observer.LoadMutation(ctx, s.Binding().Identity)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = stored.Apply(*loaded); err != nil || m.creates != creates || m.replaces != replaces {
				t.Fatal("observation changed terminal fact or storage", err)
			}
		})
	}
}

func TestOwnerRepositoryConcurrentGenerationsHaveOneFreshPermit(t *testing.T) {
	r, m, s := ownerFixture(t)
	type result struct {
		binding   mutation.Binding
		admission repoport.MutationAdmission
		err       error
	}
	results := make(chan result, 24)
	var wg sync.WaitGroup
	for n := range 24 {
		b := s.Binding()
		b.ComputerGeneration = uint64(n)
		next, err := mutation.NewPrepared(b)
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			a, err := r.AdmitMutation(context.Background(), next)
			results <- result{
				binding:   b,
				admission: a,
				err:       err,
			}
		})
	}
	wg.Wait()
	close(results)
	loaded, err := r.LoadMutation(context.Background(), s.Binding().Identity)
	if err != nil || loaded == nil {
		t.Fatal("owner record missing", err)
	}
	fresh := 0
	for v := range results {
		if v.err != nil || v.admission.Record == nil || v.admission.Record.Binding() != loaded.Binding() {
			t.Fatal("generation race did not coalesce", v.err)
		}
		switch v.admission.Status {
		case repoport.MutationAdmitted:
			fresh++
			if v.binding != loaded.Binding() {
				t.Fatal("admitted a different binding")
			}
		case repoport.MutationExisting:
		default:
			t.Fatal(v.admission.Status)
		}
	}
	if fresh != 1 || m.creates != 1 || m.replaces != 0 || len(m.files) != 1 {
		t.Fatalf("fresh=%d creates=%d replaces=%d files=%d", fresh, m.creates, m.replaces, len(m.files))
	}
}

func TestOwnerRepositoryTaskAndOwnerKeysStaySeparateAndCrossingFails(t *testing.T) {
	r, m, owner := ownerFixture(t)
	_, _, task := fixture()
	ctx := context.Background()
	admitted(t, r, task)
	admitted(t, r, owner)
	ownerKey, err := document.RecordKey(owner.Binding().Identity)
	if err != nil {
		t.Fatal(err)
	}
	taskKey, err := document.RecordKey(task.Binding().Identity)
	if err != nil || ownerKey == taskKey || m.creates != 2 || len(m.files) != 2 {
		t.Fatal("owner and task records shared a key")
	}
	ownerBytes, taskBytes := bytes.Clone(m.files[ownerKey]), bytes.Clone(m.files[taskKey])
	for _, s := range []*mutation.State{owner, task} {
		a, err := r.AdmitMutation(ctx, s)
		if err != nil || a.Status != repoport.MutationExisting || a.Record.Binding() != s.Binding() {
			t.Fatal("scopes interfered", err)
		}
	}
	m.files[ownerKey], m.files[taskKey] = taskBytes, ownerBytes
	for _, s := range []*mutation.State{owner, task} {
		got, err := r.LoadMutation(ctx, s.Binding().Identity)
		if got != nil {
			t.Fatal("crossed identity returned")
		}
		code(t, err, "WORKSPACE_MUTATION_BINDING_MISMATCH")
		_, err = r.AdmitMutation(ctx, s)
		code(t, err, "WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	if m.creates != 2 || m.replaces != 0 {
		t.Fatal("crossed records repaired or created")
	}
}

func TestOwnerRepositoryRejectsMixedKeysAndCorruptionWithoutEffects(t *testing.T) {
	r, m, s := ownerFixture(t)
	for _, change := range []func(*mutation.Identity){
		func(i *mutation.Identity) { i.Scope = "" },
		func(i *mutation.Identity) { i.Scope = "task" },
		func(i *mutation.Identity) { i.ProfileID = "" },
		func(i *mutation.Identity) { i.ComputerID = "" },
		func(i *mutation.Identity) { i.SessionID = "session" },
		func(i *mutation.Identity) { i.TaskID = "task" },
		func(i *mutation.Identity) { i.TaskEpoch = 1 },
		func(i *mutation.Identity) { i.ParticipantID = "participant" },
	} {
		id := s.Binding().Identity
		change(&id)
		key, err := document.RecordKey(id)
		if key != "" {
			t.Fatal("invalid identity got a key")
		}
		code(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
		got, err := r.LoadMutation(context.Background(), id)
		if got != nil {
			t.Fatal("invalid identity loaded")
		}
		code(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
	}
	if m.reads != 0 || m.checks != 0 || m.creates != 0 || m.replaces != 0 {
		t.Fatal("invalid identity reached storage")
	}
	admitted(t, r, s)
	key, _ := document.RecordKey(s.Binding().Identity)
	raw := bytes.Clone(m.files[key])
	m.files[key] = bytes.Replace(raw, []byte(`"computerGeneration":7`), []byte(`"computerGeneration":7.0`), 1)
	got, err := r.LoadMutation(context.Background(), s.Binding().Identity)
	if got != nil {
		t.Fatal("corrupt owner record returned")
	}
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	_, err = r.AdmitMutation(context.Background(), s)
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	if m.creates != 1 || m.replaces != 0 || bytes.Equal(m.files[key], raw) {
		t.Fatal("corrupt owner record repaired/readmitted")
	}
}
