package session

import (
	"bytes"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
)

// transitions is every transition by the name its TypeScript has.
var transitions = map[string]func(Session, any) (Session, error){
	"beginCompaction":   func(s Session, a any) (Session, error) { return s.BeginCompaction(rowRequest(a)) },
	"requestCheckpoint": func(s Session, _ any) (Session, error) { return s.RequestCheckpoint() },
	"restoreActiveBeforeSummaryDispatch": func(s Session, _ any) (Session, error) {
		return s.RestoreActiveBeforeSummaryDispatch()
	},
	"markSummaryDispatchObserved": func(s Session, _ any) (Session, error) { return s.MarkSummaryDispatchObserved() },
	"recordValidatedCheckpoint": func(s Session, a any) (Session, error) {
		f := members(a)
		epoch := int64(f["epoch"].(float64))
		return s.RecordValidatedCheckpoint(CheckpointIdentity{
			str(f["checkpointId"]), str(f["operationId"]), rowBinding(f["binding"]), epoch,
			Source(str(f["source"])), str(f["sourceBoundary"]),
		})
	},
	"markCheckpointStored":          func(s Session, _ any) (Session, error) { return s.MarkCheckpointStored() },
	"offerCheckpointHandoff":        func(s Session, _ any) (Session, error) { return s.OfferCheckpointHandoff() },
	"restoreStoredBeforeHostOffer":  func(s Session, _ any) (Session, error) { return s.RestoreStoredBeforeHostOffer() },
	"confirmHostContext":            func(s Session, a any) (Session, error) { return s.ConfirmHostContext(str(a)) },
	"markOldEpochRetired":           func(s Session, _ any) (Session, error) { return s.MarkOldEpochRetired() },
	"activateNextEpoch":             func(s Session, _ any) (Session, error) { return s.ActivateNextEpoch() },
	"blockContext":                  func(s Session, a any) (Session, error) { return s.BlockContext(str(a)) },
	"markContextOutcomeUnknown":     func(s Session, a any) (Session, error) { return s.MarkOutcomeUnknown(str(a)) },
	"resumeSourceRetirementCleanup": func(s Session, _ any) (Session, error) { return s.ResumeSourceRetirementCleanup() },
	// Go's alone: its row was recorded after the TypeScript model was gone.
	"giveUpUnconfirmed": func(s Session, _ any) (Session, error) { return s.GiveUpUnconfirmed() },
	"withdrawUnsent":    func(s Session, _ any) (Session, error) { return s.WithdrawUnsent() },
}

// rowSession reads a state without the schema's checks, as TypeScript holds it.
func rowSession(value any) Session {
	f := members(value)
	s := Session{
		Binding: rowBinding(f["binding"]), Epoch: int64(f["epoch"].(float64)), Phase: Phase(str(f["phase"])),
		LastCheckpointID: optional(f["lastCheckpointId"]), LastCompletedOperationID: optional(f["lastCompletedOperationId"]),
		BlockedCode: optional(f["blockedCode"]),
	}
	if f["operation"] != nil {
		o := members(f["operation"])
		s.Operation = &Operation{
			Request: rowRequest(f["operation"]), SourceEpoch: int64(o["sourceEpoch"].(float64)),
			SummaryDispatch: Dispatch(str(o["summaryDispatch"])),
			CheckpointID:    optional(o["checkpointId"]), HostContextRef: optional(o["hostContextRef"]),
		}
	}
	if f["lastCompletedRequest"] != nil {
		r := rowRequest(f["lastCompletedRequest"])
		s.LastCompletedRequest = &r
	}
	return s
}

// outcome spells a result as the rows do: the refusal, or what changed.
func outcome(before, after Session, err error) []byte {
	if err != nil {
		return Encode(codec.Object{{Name: "code", Value: err.Error()}})
	}
	was := members(before.Value())
	changed := codec.Object{}
	for _, member := range after.Value() {
		if !bytes.Equal(Encode(member.Value), Encode(was[member.Name])) {
			changed = append(changed, member)
		}
	}
	return Encode(codec.Object{{Name: "set", Value: changed}})
}

func TestTransitionRows(t *testing.T) {
	document := rows(t, "session")
	states := elements(t, document["states"])
	outcomes := elements(t, document["outcomes"])
	covered := map[string]bool{}
	for _, raw := range elements(t, document["runs"]) {
		run := members(raw)
		name := str(run["transition"])
		call := transitions[name]
		if call == nil {
			t.Fatalf("no Go transition for %s", name)
		}
		covered[name] = true
		results := elements(t, run["results"])
		if len(results) != len(states) {
			t.Fatalf("%s: %d results for %d states", name, len(results), len(states))
		}
		for i, state := range states {
			before := rowSession(state)
			kept := Encode(before.Value())
			after, err := call(before, run["argument"])
			want := Encode(outcomes[int(results[i].(float64))])
			if got := outcome(before, after, err); !bytes.Equal(got, want) {
				t.Fatalf("%s(%s) on %s:\n%s\nwant %s", name, Encode(run["argument"]), kept, got, want)
			}
			if !bytes.Equal(Encode(before.Value()), kept) {
				t.Fatalf("%s changed its receiver: %s", name, kept)
			}
		}
	}
	if !maps.EqualFunc(covered, transitions, func(bool, func(Session, any) (Session, error)) bool { return true }) {
		t.Fatalf("rows cover %v", slices.Sorted(maps.Keys(covered)))
	}
}

// Both sides are exhaustive: every method that returns a session, every phase,
// dispatch and refusal code is in the rows.
func TestRowsCoverTheModel(t *testing.T) {
	methods, kind := 0, reflect.TypeOf(Session{})
	for i := range kind.NumMethod() {
		signature := kind.Method(i).Type
		if signature.NumOut() == 2 && signature.Out(0) == kind {
			methods++
		}
	}
	if methods != len(transitions) {
		t.Fatalf("%d transition methods, %d in the rows", methods, len(transitions))
	}
	document := rows(t, "session")
	phases, dispatches := map[string]bool{}, map[string]bool{}
	for _, state := range elements(t, document["states"]) {
		s := rowSession(state)
		phases[string(s.Phase)] = true
		if s.Operation != nil {
			dispatches[string(s.Operation.SummaryDispatch)] = true
		}
		// The record schema reads every state back as it is.
		if read, ok := Read(s.Value()); !ok || !bytes.Equal(Encode(read.Value()), Encode(s.Value())) {
			t.Fatalf("state does not read back: %s", Encode(s.Value()))
		}
	}
	codes := map[string]bool{}
	for _, raw := range elements(t, document["outcomes"]) {
		if code := str(members(raw)["code"]); code != "" {
			codes[code] = true
		}
	}
	for name, want := range map[string]struct {
		rows     map[string]bool
		declared []string
	}{
		"phase":    {phases, declared(t, "Phase", "session.go")},
		"dispatch": {dispatches, declared(t, "Dispatch", "session.go")},
		"code":     {codes, declared(t, "Code", "session.go")},
	} {
		if got := slices.Sorted(maps.Keys(want.rows)); !slices.Equal(got, want.declared) {
			t.Errorf("%s: rows %v declared %v", name, got, want.declared)
		}
	}
	for _, phase := range declared(t, "Phase", "session.go") {
		if !Phase(phase).Valid() {
			t.Errorf("%s is a phase", phase)
		}
	}
	if Phase("").Valid() || Phase("unknown").Valid() || Dispatch("").Valid() {
		t.Error("an unknown phase or dispatch must not be read")
	}
	created := New(rowBinding(members(document["created"])["binding"]))
	if !bytes.Equal(Encode(created.Value()), Encode(document["created"])) {
		t.Errorf("created: %s", Encode(created.Value()))
	}
}

// An unresolved operation is answered only for its own request, and no
// transition takes it back to where a summary could be sent again.
func TestAnUnknownOperationIsNeverResubmitted(t *testing.T) {
	request := Request{"operation-1", RetainedAgent, "boundary-1"}
	s := Session{Epoch: 1, Phase: OutcomeUnknown, Operation: &Operation{Request: request, SourceEpoch: 1, SummaryDispatch: Observed}}
	if got, err := s.BeginCompaction(request); err != nil || got.Phase != OutcomeUnknown {
		t.Errorf("begin: %v %v", got.Phase, err)
	}
	if _, err := s.BeginCompaction(Request{"operation-2", RetainedAgent, "boundary-1"}); err != OperationInProgress {
		t.Errorf("another operation: %v", err)
	}
	// Every argument the rows try, against this unresolved session.
	for _, raw := range elements(t, rows(t, "session")["runs"]) {
		run := members(raw)
		name := str(run["transition"])
		if name == "beginCompaction" {
			continue
		}
		if got, err := transitions[name](s, run["argument"]); err == nil && got.Phase != OutcomeUnknown && name != "blockContext" {
			t.Errorf("%s reopened it as %s", name, got.Phase)
		}
	}
}

func TestReadRefusesWhatTheSchemaRefuses(t *testing.T) {
	operation := &Operation{Request: Request{"o", RetainedAgent, "b"}, SourceEpoch: 1, SummaryDispatch: Observed}
	base := Session{Binding: Binding{"a", "a", "a", "a", "a", "a", "a"}, Epoch: 1, Phase: Quiescing, Operation: operation}
	if _, ok := Read(base.Value()); !ok {
		t.Fatal("base")
	}
	// A record from before the completed request was kept has no such key.
	legacy := slices.DeleteFunc(base.Value(), func(m codec.Member) bool { return m.Name == "lastCompletedRequest" })
	if got, ok := Read(legacy); !ok || got.LastCompletedRequest != nil {
		t.Error("a legacy session reads")
	}
	set := func(value codec.Object, name string, to any) codec.Object {
		out := slices.Clone(value)
		for i := range out {
			if out[i].Name == name {
				out[i].Value = to
			}
		}
		return out
	}
	long := codec.Object{{Name: "operationId", Value: "o"}}
	for name, value := range map[string]any{
		"binding": set(base.Value(), "binding", codec.Object{}), "epoch": set(base.Value(), "epoch", 0.0),
		"phase": set(base.Value(), "phase", "resubmit"), "operation": set(base.Value(), "operation", long),
		"checkpoint": set(base.Value(), "lastCheckpointId", ""), "completed": set(base.Value(), "lastCompletedOperationId", ""),
		"blocked": set(base.Value(), "blockedCode", string(bytes.Repeat([]byte("a"), 161))),
		"request": set(base.Value(), "lastCompletedRequest", Request{"other", RetainedAgent, "b"}.Value()),
		"shape":   set(base.Value(), "lastCompletedRequest", long),
		"extra":   append(base.Value(), codec.Member{Name: "extra", Value: nil}),
		"missing": base.Value()[1:],
		"absent":  nil,
	} {
		if _, ok := Read(value); ok {
			t.Errorf("%s accepted", name)
		}
	}
	for _, name := range []string{"sourceEpoch", "summaryDispatch", "checkpointId", "hostContextRef", "source"} {
		raw := members(base.Value())["operation"].(codec.Object)
		if _, ok := Read(set(base.Value(), "operation", set(raw, name, false))); ok {
			t.Errorf("operation %s accepted", name)
		}
	}
}
