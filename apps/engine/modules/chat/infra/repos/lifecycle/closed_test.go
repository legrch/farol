package lifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// CPU-only canonical fixtures and callback sequencing, not native lock/profile
// evidence. This exact prefix is the only test lane authorized for this writer.
func TestClosedInspectionPureLifecycleClassification(t *testing.T) {
	for _, kind := range []string{"empty-v2", "empty-v3", "empty-successor", "admitted", "retirement", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			r := inspectionEmptyRecord()
			accept := true
			switch kind {
			case "empty-v2":
				r.Version = 2
			case "empty-successor":
				r.Incarnations = []string{"old", scope.BackendGeneration}
			case "admitted":
				r.Writes, accept = []repo.JournalWrite{admissionWrite(t)}, false
			case "retirement":
				r.Retirement = &journal.RetirementWrite{Scope: scope, Root: fixtureRoot, Revision: 1, Turns: []journal.RetirementTurn{}}
				accept = false
			case "unknown":
				r, accept = inspectionUnknownRecord(t), false
			}
			raw := inspectionEncode(t, r)
			observed, err := inspectRecord(raw, inspectionFixtureRoot(), inspectionLimits)
			if err != nil {
				t.Fatal(err)
			}
			got, err := closedInspectionMetadata(observed, scope)
			if accept {
				if err != nil || got.Scope != scope || got.Root != fixtureRoot || got.SnapshotDigest != observed.SnapshotDigest || got.Version != r.Version || got.Revision != 0 || strings.Join(got.Incarnations, ",") != strings.Join(r.Incarnations, ",") {
					t.Fatal("empty metadata differs", got, err)
				}
				got.Incarnations[0] = "changed"
				if observed.Incarnations[0] != r.Incarnations[0] {
					t.Fatal("metadata aliases canonical projection")
				}
				if _, ok := any(got).(repo.CleanRetirement); ok {
					t.Fatal("diagnostic became retirement proof")
				}
			} else if !errors.Is(err, Refused) {
				t.Fatal("nonempty/retired journal accepted", err)
			}
			wrong := scope
			wrong.BackendGeneration = "wrong"
			if _, err := closedInspectionMetadata(observed, wrong); !errors.Is(err, Refused) {
				t.Fatal("crossed current scope accepted", err)
			}
		})
	}
	raw := inspectionEncode(t, inspectionEmptyRecord())
	if _, err := inspectRecord(append(raw, ' '), inspectionFixtureRoot(), inspectionLimits); !errors.Is(err, Invalid) {
		t.Fatal("canonical decoder bypassed", err)
	}
	if _, err := closedInspectionMetadata(nil, scope); !errors.Is(err, Refused) {
		t.Fatal("nil projection accepted", err)
	}
}

func TestClosedInspectionPureLifecycleCallbackAndInput(t *testing.T) {
	callbackErr := errors.New("caller stopped")
	for _, kind := range []string{"success", "callback-error", "recheck-error", "cancelled-before", "cancelled-during"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			order := ""
			value := ClosedInspection{Incarnations: []string{"backend"}}
			if kind == "cancelled-before" {
				cancel()
			}
			err := closedInspectionCallback(ctx, value, func() error {
				order += "recheck"
				if kind == "recheck-error" {
					return failure(Unavailable, false)
				}
				return nil
			}, func(v ClosedInspection) error {
				order += "callback/"
				v.Incarnations[0] = "caller"
				if kind == "cancelled-during" {
					cancel()
				}
				if kind == "callback-error" || kind == "recheck-error" {
					return callbackErr
				}
				return nil
			})
			want := error(nil)
			switch kind {
			case "callback-error":
				want = callbackErr
			case "recheck-error":
				want = Unavailable
			case "cancelled-before", "cancelled-during":
				want = Cancelled
			}
			if !errors.Is(err, want) || value.Incarnations[0] != "backend" || kind == "cancelled-before" && order != "" || kind != "cancelled-before" && order != "callback/recheck" {
				t.Fatal("callback/recheck contract differs", order, err)
			}
		})
	}
	// Every case fails before any native IO, even on a supported host.
	if err := WithClosedInspection(context.Background(), Root{}, scope, inspectionLimits, nil); !errors.Is(err, Invalid) {
		t.Fatal("nil callback accepted", err)
	}
	for _, limits := range []Limits{{}, {Bytes: 1024*1024 + 1, Records: 1}, {Bytes: 1024, Records: 4097}} {
		if err := WithClosedInspection(context.Background(), inspectionFixtureRoot(), scope, limits, func(ClosedInspection) error { t.Fatal("invalid input called callback"); return nil }); !errors.Is(err, Invalid) {
			t.Fatal("unbounded input accepted", err)
		}
	}
}

func interruptedRetirementPureRecord() record {
	r := inspectionEmptyRecord()
	r.Retirement = &journal.RetirementWrite{Scope: r.Scope, Root: r.Root, Revision: 1, Turns: []journal.RetirementTurn{}}
	return r
}

// CPU-only canonical metadata and lease callbacks. No native files or locks.
func TestInterruptedRetirementPureLifecycleExactWriteAndCopy(t *testing.T) {
	for _, version := range []int{2, 3} {
		r := interruptedRetirementPureRecord()
		r.Version = version
		if version == 3 {
			r.Incarnations = []string{"prior", scope.BackendGeneration}
		}
		raw := inspectionEncode(t, r)
		got, err := interruptedRetirementInspectionMetadata(raw, inspectionFixtureRoot(), scope, inspectionLimits)
		if err != nil || got.Scope != scope || got.Root != fixtureRoot || got.SnapshotDigest != sha256.Sum256(raw) || got.Version != version || got.Revision != 1 || got.Retirement == nil || !journal.SameRetirement(*got.Retirement, *r.Retirement) {
			t.Fatal("exact retired metadata differs", got, err)
		}
		observed, err := inspectRecord(raw, inspectionFixtureRoot(), inspectionLimits)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := closedInspectionMetadata(observed, scope); !errors.Is(err, Refused) {
			t.Fatal("retirement broadened ordinary closed inspection", err)
		}
		before := journal.CopyRetirement(*got.Retirement)
		l := &ClosedLease{value: got, verify: func() error { return nil }, close: func() error { return nil }}
		v, err := l.Observation()
		if err != nil {
			t.Fatal(err)
		}
		v.Retirement.Scope.BackendGeneration = "changed"
		v.Retirement.Turns = append(v.Retirement.Turns, journal.RetirementTurn{})
		v.Incarnations[0] = "changed"
		again, err := l.Observation()
		if err != nil || !journal.SameRetirement(*again.Retirement, before) || !reflect.DeepEqual(again.Incarnations, got.Incarnations) || again.Retirement == got.Retirement {
			t.Fatal("lease observation aliases retained retirement", err)
		}
		if err := closedInspectionCallback(context.Background(), got, func() error { return nil }, func(v ClosedInspection) error {
			v.Retirement.Root.Inode++
			return nil
		}); err != nil || !journal.SameRetirement(*got.Retirement, before) {
			t.Fatal("callback aliases retained retirement", err)
		}
		if _, ok := any(got).(repo.CleanRetirement); ok {
			t.Fatal("inspection manufactured CleanRetirement")
		}
		data, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		var external map[string]json.RawMessage
		if json.Unmarshal(data, &external) != nil || external["Retirement"] != nil {
			t.Fatal("internal retirement entered diagnostics")
		}
	}
}

func TestInterruptedRetirementPureLifecycleRefusals(t *testing.T) {
	for _, kind := range []string{"unretired", "admitted", "unknown", "scope", "root", "retirement-scope", "retirement-root", "revision", "previous-revision", "nil-turns", "nonempty-retirement", "noncanonical", "malformed"} {
		t.Run(kind, func(t *testing.T) {
			r := interruptedRetirementPureRecord()
			current, root := scope, inspectionFixtureRoot()
			switch kind {
			case "unretired":
				r.Retirement = nil
			case "admitted":
				r = inspectionEmptyRecord()
				r.Writes = []repo.JournalWrite{admissionWrite(t)}
			case "unknown":
				r = inspectionUnknownRecord(t)
			case "scope":
				current.BackendGeneration = "prior"
			case "root":
				root.Inode++
			case "retirement-scope":
				r.Retirement.Scope.BackendGeneration = "prior"
			case "retirement-root":
				r.Retirement.Root.Inode++
			case "revision":
				r.Retirement.Revision++
			case "previous-revision":
				r.Retirement.PreviousRevision++
			case "nil-turns":
				r.Retirement.Turns = nil
			case "nonempty-retirement":
				r.Retirement.Turns = []journal.RetirementTurn{{}}
			}
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "noncanonical" {
				raw = append(raw, ' ')
			} else if kind == "malformed" {
				raw = []byte("{}")
			}
			before := string(raw)
			if v, err := interruptedRetirementInspectionMetadata(raw, root, current, inspectionLimits); err == nil || v.Retirement != nil || string(raw) != before {
				t.Fatal("unsafe retired inspection accepted or mutated", v, err)
			}
		})
	}
	// The normal variant continues to return no retirement for an unretired
	// scope; adding the field did not change its former classification.
	raw := inspectionEncode(t, inspectionEmptyRecord())
	o, err := inspectRecord(raw, inspectionFixtureRoot(), inspectionLimits)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := closedInspectionMetadata(o, scope); err != nil || v.Retirement != nil || v.Revision != 0 {
		t.Fatal("ordinary inspection changed", v, err)
	}
	for _, ctx := range []context.Context{nil, cancelledInterruptedContext()} {
		if l, err := AcquireInterruptedRetirementInspection(ctx, Root{}, scope, inspectionLimits); l != nil || !errors.Is(err, Cancelled) {
			t.Fatal("cancelled input reached IO", err)
		}
	}
	for _, limits := range []Limits{{}, {Bytes: 1024*1024 + 1, Records: 1}, {Bytes: 1024, Records: 4097}} {
		if l, err := AcquireInterruptedRetirementInspection(context.Background(), inspectionFixtureRoot(), scope, limits); l != nil || !errors.Is(err, Invalid) {
			t.Fatal("unbounded input reached IO", err)
		}
	}
}

func cancelledInterruptedContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestInterruptedRetirementPureLifecycleLeaseFailureIsSticky(t *testing.T) {
	got, err := interruptedRetirementInspectionMetadata(inspectionEncode(t, interruptedRetirementPureRecord()), inspectionFixtureRoot(), scope, inspectionLimits)
	if err != nil {
		t.Fatal(err)
	}
	checks, closes := 0, 0
	l := &ClosedLease{value: got, verify: func() error { checks++; return failure(Unavailable, false) }, close: func() error { closes++; return nil }}
	first := l.Verify()
	if first == nil || l.Verify() != first || checks != 1 {
		t.Fatal("failed verification was retried")
	}
	if _, err := l.Observation(); err == nil {
		t.Fatal("failed lease exposed retirement")
	}
	if l.Close() != nil || l.Close() != nil || closes != 1 {
		t.Fatal("close was retried")
	}
}
