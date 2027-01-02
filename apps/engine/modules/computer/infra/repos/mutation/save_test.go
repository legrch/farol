package mutation

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
)

func TestSaveUncertaintyDoesNotReclassifyOrRetry(t *testing.T) {
	for _, visible := range []bool{false, true} {
		r, m, s := fixture()
		admitted(t, r, s)
		m.replaceErr = errors.New("lost terminal ack")
		m.visibleBeforeError = visible
		final := completed(t, s)
		code(t, r.SaveMutation(context.Background(), final), "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
		code(t, r.SaveMutation(context.Background(), final), "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
		_, err := r.LoadMutation(context.Background(), s.Binding().Identity)
		code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
		if m.replaces != 1 {
			t.Fatal("Save retried")
		}
		key, _ := document.RecordKey(s.Binding().Identity)
		seen, err := document.Decode(m.files[key])
		if err != nil || visible && seen.Phase() != mutation.Completed || !visible && seen.Phase() != mutation.Prepared {
			t.Fatal("unknown bytes were repaired")
		}
	}
}

func TestCancellationPublicationAndCrossedAck(t *testing.T) {
	for _, phase := range []string{"cancel-admit", "crossed-admit", "check-admit", "cancel-save"} {
		t.Run(phase, func(t *testing.T) {
			r, m, s := fixture()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch phase {
			case "cancel-admit":
				m.afterCreate = cancel
			case "crossed-admit":
				m.crossed = true
			case "check-admit":
				m.afterCreate = func() { m.checkErr = errors.New("root changed") }
			case "cancel-save":
				admitted(t, r, s)
				m.afterReplace = cancel
			}
			var err error
			if phase == "cancel-save" {
				err = r.SaveMutation(ctx, completed(t, s))
			} else {
				_, err = r.AdmitMutation(ctx, s)
			}
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if !r.fenced {
				t.Fatal("uncertainty not fenced")
			}
		})
	}
	r, m, s := fixture()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := r.AdmitMutation(ctx, s)
	code(t, err, "WORKSPACE_MUTATION_CANCELLED")
	if m.creates != 0 || m.reads != 0 {
		t.Fatal("cancel before intent wrote")
	}
	r, m, s = fixture()
	admitted(t, r, s)
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	m.afterRead = cancel
	_, err = r.AdmitMutation(ctx, s)
	code(t, err, "WORKSPACE_MUTATION_CANCELLED")
}

func TestTerminalImmutabilityBindingAndInvalidStorage(t *testing.T) {
	r, m, s := fixture()
	code(t, r.SaveMutation(context.Background(), completed(t, s)), "WORKSPACE_MUTATION_STATE_MISSING")
	admitted(t, r, s)
	b := s.Binding()
	b.WorkspaceID = "changed"
	changed, _ := mutation.NewPrepared(b)
	code(t, r.SaveMutation(context.Background(), completed(t, changed)), "WORKSPACE_MUTATION_BINDING_MISMATCH")
	if err := r.SaveMutation(context.Background(), completed(t, s)); err != nil {
		t.Fatal(err)
	}
	denied, _ := s.Refuse(mutation.Failure{
		Code:   "AUTHORITY_PATH_DENIED",
		Source: "task-grant",
	})
	code(t, r.SaveMutation(context.Background(), denied), "WORKSPACE_MUTATION_TERMINAL_IMMUTABLE")
	code(t, r.SaveMutation(context.Background(), s), "WORKSPACE_MUTATION_TERMINAL_IMMUTABLE")
	key, _ := document.RecordKey(s.Binding().Identity)
	m.files[key] = []byte("bad bytes")
	_, err := r.LoadMutation(context.Background(), s.Binding().Identity)
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	if m.replaces != 1 {
		t.Fatal("invalid observation performed repair")
	}
}

func TestV1UnsupportedTerminalDoesNotRewriteKnownRecord(t *testing.T) {
	r, m, s := fixture()
	admitted(t, r, s)
	f, err := s.Refuse(mutation.Failure{
		Code:   "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
		Source: "authority-store",
	})
	if err != nil {
		t.Fatal(err)
	}
	code(t, r.SaveMutation(context.Background(), f), "WORKSPACE_MUTATION_STATE_INVALID")
	if m.replaces != 0 || r.fenced {
		t.Fatal("format limit changed storage or publication state")
	}
}

// A release older than a code refuses to start over a record that holds it, so
// Save writes the refusal that release reads and the live answer keeps its own.
func TestSaveWritesOnlyCodesThePreviousReleaseReads(t *testing.T) {
	for name, open := range journals(t) {
		t.Run(name, func(t *testing.T) {
			r, m, prepared := open()
			admitted(t, r, prepared)
			final, err := prepared.Refuse(mutation.Failure{
				Code:   "WORKSPACE_METADATA_NOT_KEPT",
				Source: "native-workspace",
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			if err := r.SaveMutation(ctx, final); err != nil {
				t.Fatal(err)
			}
			key, err := document.RecordKey(final.Binding().Identity)
			if err != nil {
				t.Fatal(err)
			}
			var saved struct {
				Record struct {
					Outcome struct {
						Code string
					}
				}
			}
			if err := json.Unmarshal(m.files[key], &saved); err != nil {
				t.Fatal(err)
			}
			if code := saved.Record.Outcome.Code; code != "WORKSPACE_PATH_REFUSED" || !slices.Contains(previousReleaseCodes, code) {
				t.Fatal("saved", code)
			}
			if got := final.Failure().Code; got != "WORKSPACE_METADATA_NOT_KEPT" {
				t.Fatal("the answer in memory changed", got)
			}
			loaded, err := r.LoadMutation(ctx, final.Binding().Identity)
			if err != nil || loaded.Failure().Code != "WORKSPACE_PATH_REFUSED" {
				t.Fatal("replay", loaded, err)
			}
			if err := r.SaveMutation(ctx, final); err != nil || m.replaces != 1 {
				t.Fatal("the same answer wrote again", err, m.replaces)
			}
		})
	}
}
