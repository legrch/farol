package delivery

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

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
	successes := 0
	for range 20 {
		if _, err := s.execute(context.Background(), p, reserved(p)); err == nil {
			successes++
		} else {
			requireError(t, err, errConsumed)
		}
	}
	if successes != 1 || o.executes != 1 {
		t.Fatalf("successes=%d executes=%d", successes, o.executes)
	}
	want := request()
	want.Authority = reserved(p)
	if !reflect.DeepEqual(o.request, want) || o.selected != s.selection(p.Binding()) {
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
	_, err := s.execute(context.Background(), &copy, reserved(&copy))
	requireError(t, err, errConsumed)
	other, _, _ := setup(t)
	_, err = other.execute(context.Background(), p, reserved(p))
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
				store.saveHook = func(_ context.Context, c delivery.Change) (delivery.Saved, error) {
					store.snapshot.Revision++
					if mode == "foreign-race" {
						p := delivery.Pending{Backend: "go-owner-v2", OperationID: fixtureID("foreign"), ProfileID: fixtureID("profile"), WorkspaceID: fixtureID("workspace"), RelativePath: "other.txt", ComputerGeneration: 7, BeforeSHA256: strings.Repeat("c", 64), SubmittedAt: "2026-10-04T00:00:00Z"}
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
			store.saveHook = func(_ context.Context, c delivery.Change) (delivery.Saved, error) {
				switch mode {
				case "error-before":
					return delivery.Saved{}, errors.New("storage failed before uncertain boundary")
				case "error-after":
					out := store.commit(c)
					return out, errors.New("reply lost")
				case "unknown-before":
					return delivery.Saved{Written: document.Unknown}, nil
				case "unknown-after":
					store.commit(c)
					return delivery.Saved{Written: document.Unknown}, nil
				case "zero":
					return delivery.Saved{}, nil
				case "missing-readback":
					return delivery.Saved{Written: document.Committed}, nil
				case "wrong-readback":
					out := store.commit(c)
					out.Readback.Revision++
					return out, nil
				default:
					out := store.commit(c)
					out.Written = document.NotWritten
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
			_, err = s.execute(context.Background(), p, reserved(p))
			requireError(t, err, errConsumed)
			requireError(t, s.freeze(context.Background()), errFenced)
			if store.loads != loads || store.saves != 1 || o.executes != 0 {
				t.Fatal("uncertain publication was reloaded/retried/dispatched")
			}
		})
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
			_, err := s.execute(context.Background(), p, reserved(p))
			if err == nil {
				t.Fatal("stale execution allowed")
			}
			_, err = s.execute(context.Background(), p, reserved(p))
			requireError(t, err, errConsumed)
			if o.executes != 0 {
				t.Fatal("stale/foreign pending dispatched")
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
					store.saveHook = func(context.Context, delivery.Change) (delivery.Saved, error) {
						cancel()
						return delivery.Saved{Written: document.NotWritten}, nil
					}
				case "after-commit":
					store.saveHook = func(_ context.Context, c delivery.Change) (delivery.Saved, error) {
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
			_, err := s.execute(ctx, p, reserved(p))
			requireError(t, err, context.Canceled)
			_, err = s.execute(context.Background(), p, reserved(p))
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
				r.Operation = mutation.Edit{}
			}
			_, err := s.begin(context.Background(), selected(s, "op"), r)
			requireError(t, err, errInvalid)
			if store.loads != 0 || store.saves != 0 {
				t.Fatal("invalid request reached store")
			}
		})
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
				r.Operation.Edits = make([]mutation.TextEdit, 257)
				for i := range r.Operation.Edits {
					r.Operation.Edits[i] = mutation.TextEdit{OldText: "before", NewText: "after"}
				}
			}
			_, err := s.begin(context.Background(), selected(s, "op"), r)
			requireError(t, err, errInvalid)
			if store.saves != 0 || store.loads != 0 {
				t.Fatal("invalid state.Edit passed the explicit domain mapping")
			}
		})
	}
}
