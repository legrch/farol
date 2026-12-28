package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Tests use an injected plan and journal, never a live provider or workspace.
func TestSelfTestWireStartOnceAndObserveOriginal(t *testing.T) {
	s, _, journal, native, in := connectorMutationFixture(t)
	store := &factoryJournal{chatMutationJournal: journal, durablePlanStore: &durablePlanStore{}}
	s.mutations().dependencies.Repository = store
	const id = "00000000-0000-4000-8000-000000000001"
	execution, err := s.newConnectorSelfTest(context.Background(), connectorSlotHandle(t, s), "work", id, connectordesktop.PublicationFromWire(in.Publication))
	if err != nil {
		t.Fatal(err)
	}
	ids, _ := selfTestIDsV4(id)
	plan := &durablePlanFake{ids: ids}
	selftestsvc.SetPlan(execution, plan, 4)
	selectSelfTestExecution(t, s, execution)
	startBody, _ := json.Marshal(wire.ComputerSelfTestStart{Publication: in.Publication, WorkspaceId: "work"})
	start := envelope.Request{RequestID: "start", OperationID: id, Body: startBody}
	methods := s.Methods()
	marked, err := methods["computer.selftest.marker.begin"].Handle(context.Background(), envelope.Request{RequestID: "marker", OperationID: id, Body: startBody})
	if err != nil || marked == nil || marked.Status != "ok" || store.markerAdmissions != 1 {
		t.Fatal("marker admission failed", marked, err)
	}
	reserved, err := methods["computer.selftest.reserve"].Handle(context.Background(), envelope.Request{RequestID: "reserve", OperationID: id, Body: startBody})
	if err != nil || reserved == nil || reserved.Status != "ok" || wire.Validate("ComputerSelfTestObserve", reserved.Data) != nil || plan.calls != 0 || store.durablePlanStore.admits != 1 {
		t.Fatal("reservation did not durably precede start", reserved, err)
	}
	for range 2 {
		out, err := methods["computer.selftest.start"].Handle(context.Background(), start)
		if err != nil || out == nil || out.Status != "ok" || wire.Validate("ComputerSelfTestReport", out.Data) != nil {
			t.Fatal("start response", out, err)
		}
		var report wire.ComputerSelfTestReport
		if json.Unmarshal(out.Data, &report) != nil || report.OperationId != id || report.Status != "partial" || len(report.Steps) != 15 {
			t.Fatal("wrong report", report)
		}
		if report.PlanVersion == nil || *report.PlanVersion != "4" || report.Steps[9].Name != "directory search" || report.Steps[9].Status != "pass" || report.Steps[9].OperationId == nil || *report.Steps[9].OperationId != ids.DirectorySearch || report.Steps[13].Name != "git availability" || report.Steps[13].Status != "pass" || report.Steps[13].OperationId == nil || *report.Steps[13].OperationId != ids.GitVersion || report.Steps[14].Name != "git and hooks" || report.Steps[14].Status != "not_tested" {
			t.Fatal("directory coverage or remaining limits misreported", report)
		}
	}
	if plan.calls != 14 || store.durablePlanStore.admits != 1 || store.durablePlanStore.saves != 1 || native.calls != 0 {
		t.Fatal("repeated child effects")
	}
	version := "4"
	body, _ := json.Marshal(wire.ComputerSelfTestObserve{OperationId: id, WorkspaceId: "work", ComputerGeneration: in.Publication.Generation, PlanVersion: &version})
	out, err := methods["computer.selftest.observe"].Handle(context.Background(), envelope.Request{RequestID: "observe", Body: body})
	if err != nil || out == nil || out.Status != "ok" || wire.Validate("ComputerSelfTestReport", out.Data) != nil || plan.calls != 14 {
		t.Fatal("observation dispatched", out, err)
	}
	var report wire.ComputerSelfTestReport
	if json.Unmarshal(out.Data, &report) != nil || report.Status != "partial" {
		t.Fatal("stored result lost", report)
	}
}

func TestSelfTestWireObservesVersionTwoWithoutReinterpretingOldRecords(t *testing.T) {
	s, _, journal, native, in := connectorMutationFixture(t)
	store := &factoryJournal{chatMutationJournal: journal, durablePlanStore: &durablePlanStore{}}
	s.mutations().dependencies.Repository = store
	const id = "00000000-0000-4000-8000-000000000001"
	execution, err := s.newConnectorSelfTest(context.Background(), connectorSlotHandle(t, s), "work", id, connectordesktop.PublicationFromWire(in.Publication))
	if err != nil {
		t.Fatal(err)
	}
	binding := execution.Binding()
	binding.Version = 2
	store.record, err = state.RestoreSelfTest(binding, state.Failed, &state.SelfTestResult{Status: "failed", Steps: []state.SelfTestStep{{Name: "scratch", Status: "fail", Operation: id}}})
	if err != nil {
		t.Fatal(err)
	}
	method := s.Methods()["computer.selftest.observe"]
	version := "2"
	input := wire.ComputerSelfTestObserve{OperationId: id, WorkspaceId: "work", ComputerGeneration: in.Publication.Generation, PlanVersion: &version}
	body, _ := json.Marshal(input)
	out, err := method.Handle(context.Background(), envelope.Request{RequestID: "observe", Body: body})
	var report wire.ComputerSelfTestReport
	if err != nil || out == nil || out.Status != "ok" || json.Unmarshal(out.Data, &report) != nil || report.PlanVersion == nil || *report.PlanVersion != "2" || report.Status != "fail" {
		t.Fatal("version two history not observed", out, err)
	}
	input.PlanVersion = nil // Old clients explicitly retain version-one semantics.
	body, _ = json.Marshal(input)
	out, err = method.Handle(context.Background(), envelope.Request{RequestID: "old-observe", Body: body})
	if err != nil || out == nil || out.Status != "unavailable" || journal.admits != 0 || native.calls != 0 {
		t.Fatal("wrong version disclosed or dispatched", out, err)
	}
}

func TestSelfTestWireRejectsMalformedRequestsBeforeAdmission(t *testing.T) {
	s, _, journal, native, _ := connectorMutationFixture(t)
	methods := s.Methods()
	for name, req := range map[string]envelope.Request{
		"computer.selftest.marker.history": {RequestID: "markers", OperationID: "unexpected", Body: []byte(`{}`)},
		"computer.selftest.marker.begin":   {RequestID: "marker", OperationID: "bad", Body: []byte(`{}`)},
		"computer.selftest.history":        {RequestID: "history", OperationID: "unexpected", Body: []byte(`{}`)},
		"computer.selftest.reserve":        {RequestID: "reserve", OperationID: "bad", Body: []byte(`{}`)},
		"computer.selftest.start":          {RequestID: "start", OperationID: "bad", Body: []byte(`{}`)},
		"computer.selftest.observe":        {RequestID: "observe", OperationID: "unexpected", Body: []byte(`{}`)},
	} {
		out, err := methods[name].Handle(context.Background(), req)
		if err != nil || out == nil || out.Status != "refused" || journal.admits != 0 || native.calls != 0 {
			t.Fatal("malformed request admitted", name, out, err)
		}
	}
}

func TestSelfTestWireMarkerHistoryReadsOriginalSelection(t *testing.T) {
	s, _, journal, native, in := connectorMutationFixture(t)
	store := &observationHistoryJournal{factoryJournal: &factoryJournal{chatMutationJournal: journal, durablePlanStore: &durablePlanStore{}}}
	s.mutations().dependencies.Repository = store
	const id = "00000000-0000-4000-8000-000000000001"
	execution, err := s.newConnectorSelfTest(context.Background(), connectorSlotHandle(t, s), "work", id, connectordesktop.PublicationFromWire(in.Publication))
	if err != nil {
		t.Fatal(err)
	}
	store.markers = []computerrepo.SelfTestMarkerHistoryEntry{{Binding: execution.Binding(), Phase: state.SelfTestMarkerSettling}}
	body, _ := json.Marshal(wire.ComputerSelfTestHistoryRequest{WorkspaceId: "work"})
	out, err := s.Methods()["computer.selftest.marker.history"].Handle(context.Background(), envelope.Request{RequestID: "markers", Body: body})
	var result wire.ComputerSelfTestMarkerHistory
	if err != nil || out == nil || out.Status != "ok" || json.Unmarshal(out.Data, &result) != nil || len(result.Entries) != 1 || result.Entries[0].Selection.OperationId != id || result.Entries[0].Phase != "settling" {
		t.Fatal("marker not observed", out, err)
	}
	if store.markerAdmissions != 0 || journal.admits != 0 || native.calls != 0 {
		t.Fatal("history caused effects")
	}
}

func TestSelfTestWireHistoryReturnsOriginalWithoutExecution(t *testing.T) {
	s, _, journal, native, in := connectorMutationFixture(t)
	store := &observationHistoryJournal{factoryJournal: &factoryJournal{chatMutationJournal: journal, durablePlanStore: &durablePlanStore{}}}
	s.mutations().dependencies.Repository = store
	const id = "00000000-0000-4000-8000-000000000001"
	execution, err := s.newConnectorSelfTest(context.Background(), connectorSlotHandle(t, s), "work", id, connectordesktop.PublicationFromWire(in.Publication))
	if err != nil {
		t.Fatal(err)
	}
	store.entries = []computerrepo.SelfTestHistoryEntry{{Binding: execution.Binding(), Phase: state.Prepared}}
	body, _ := json.Marshal(wire.ComputerSelfTestHistoryRequest{WorkspaceId: "work"})
	out, err := s.Methods()["computer.selftest.history"].Handle(context.Background(), envelope.Request{RequestID: "history", Body: body})
	var history wire.ComputerSelfTestHistory
	if err != nil || out == nil || out.Status != "ok" || json.Unmarshal(out.Data, &history) != nil || len(history.Entries) != 1 || history.Entries[0].Selection.OperationId != id || history.Entries[0].Phase != "prepared" {
		t.Fatal("original history not observed", out, err)
	}
	if store.durablePlanStore.admits != 0 || journal.admits != 0 || native.calls != 0 {
		t.Fatal("history caused effects")
	}
}

func TestSelfTestWireStartRequiresOriginalLiveReservation(t *testing.T) {
	s, _, journal, native, in := connectorMutationFixture(t)
	store := &factoryJournal{chatMutationJournal: journal, durablePlanStore: &durablePlanStore{}}
	s.mutations().dependencies.Repository = store
	const id = "00000000-0000-4000-8000-000000000001"
	body, _ := json.Marshal(wire.ComputerSelfTestStart{Publication: in.Publication, WorkspaceId: "work"})
	methods := s.Methods()
	out, err := methods["computer.selftest.start"].Handle(context.Background(), envelope.Request{RequestID: "start", OperationID: id, Body: body})
	if err != nil || out == nil || out.Status != "refused" || store.durablePlanStore.admits != 0 || native.calls != 0 {
		t.Fatal("unreserved start dispatched", out, err)
	}
	// A durable Prepared record read after restart never supplies a live permit.
	binding := state.SelfTestBinding{Identity: state.Identity{Scope: state.ScopeOwnerSettings, OperationID: id, OwnerID: s.root.ownerID, ProfileID: s.root.peer.ProfileId, ComputerID: s.root.computerID}, WorkspaceID: "work", ComputerGeneration: 3, Version: 2}
	store.record, err = state.RestoreSelfTest(binding, state.Prepared, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err = methods["computer.selftest.reserve"].Handle(context.Background(), envelope.Request{RequestID: "reserve", OperationID: id, Body: body})
	if err != nil || out == nil || out.Status != "refused" || store.durablePlanStore.admits != 0 || native.calls != 0 {
		t.Fatal("old reservation became a permit", out, err)
	}
	store.marker, err = state.RestoreSelfTestMarker(binding, state.SelfTestMarkerSelected)
	if err != nil {
		t.Fatal(err)
	}
	out, err = methods["computer.selftest.marker.begin"].Handle(context.Background(), envelope.Request{RequestID: "marker", OperationID: id, Body: body})
	if err != nil || out == nil || out.Status != "unknown" || store.markerAdmissions != 1 || store.durablePlanStore.admits != 0 {
		t.Fatal("old marker granted permit", out, err)
	}
	out, err = methods["computer.selftest.start"].Handle(context.Background(), envelope.Request{RequestID: "late-start", OperationID: id, Body: body})
	if err != nil || out == nil || native.calls != 0 || store.durablePlanStore.saves != 0 {
		t.Fatal("old reservation executed", out, err)
	}
}

// selfTestWireRig is one open connector whose self-test routes run over
// injected stores and an injected plan, with the registry entry the first
// route would select already in place. The six requests are valid for it.
type selfTestWireRig struct {
	s         *computerConnector
	store     *selfTestAdmissionProbeStore
	native    *chatMutationNative
	journal   *chatMutationJournal
	plan      *durablePlanFake
	execution *selftestsvc.Execution
	open      wire.ComputerConnectorOpen
	id        string
	methods   map[string]envelope.Method
	requests  []selfTestWireRequest
}

type selfTestWireRequest struct {
	method string
	envelope.Request
}

// selectSelfTestExecution retains execution as the original durable parent
// its connector's registry selected.
func selectSelfTestExecution(t *testing.T, s *computerConnector, execution *selftestsvc.Execution) {
	t.Helper()
	if _, err := s.mutations().selftest.SelectExecution(context.Background(), selftestsvc.SelectExecutionCommand{Execution: execution}); err != nil {
		t.Fatal(err)
	}
}

var selfTestWireMethodNames = []string{"computer.selftest.marker.history", "computer.selftest.marker.begin", "computer.selftest.history", "computer.selftest.reserve", "computer.selftest.start", "computer.selftest.observe"}

func newSelfTestWireRig(t *testing.T) *selfTestWireRig {
	t.Helper()
	s, _, journal, native, in := connectorMutationFixture(t)
	store := &selfTestAdmissionProbeStore{observationHistoryJournal: &observationHistoryJournal{factoryJournal: &factoryJournal{chatMutationJournal: journal, durablePlanStore: &durablePlanStore{}}}}
	s.mutations().dependencies.Repository = store
	const id = "00000000-0000-4000-8000-000000000001"
	execution, err := s.newConnectorSelfTest(context.Background(), connectorSlotHandle(t, s), "work", id, connectordesktop.PublicationFromWire(in.Publication))
	if err != nil {
		t.Fatal(err)
	}
	ids, _ := selfTestIDsV4(id)
	plan := &durablePlanFake{ids: ids}
	selftestsvc.SetPlan(execution, plan, 4)
	selectSelfTestExecution(t, s, execution)
	store.markers = []computerrepo.SelfTestMarkerHistoryEntry{{Binding: execution.Binding(), Phase: state.SelfTestMarkerSelected}}
	store.entries = []computerrepo.SelfTestHistoryEntry{{Binding: execution.Binding(), Phase: state.Prepared}}
	history, _ := json.Marshal(wire.ComputerSelfTestHistoryRequest{WorkspaceId: "work"})
	start, _ := json.Marshal(wire.ComputerSelfTestStart{Publication: in.Publication, WorkspaceId: "work"})
	version := "4"
	observe, _ := json.Marshal(wire.ComputerSelfTestObserve{OperationId: id, WorkspaceId: "work", ComputerGeneration: in.Publication.Generation, PlanVersion: &version})
	return &selfTestWireRig{s: s, store: store, native: native, journal: journal, plan: plan, execution: execution, open: in, id: id, methods: s.Methods(), requests: []selfTestWireRequest{
		{"computer.selftest.marker.history", envelope.Request{RequestID: "markers", Body: history}},
		{"computer.selftest.marker.begin", envelope.Request{RequestID: "marker", OperationID: id, Body: start}},
		{"computer.selftest.history", envelope.Request{RequestID: "history", Body: history}},
		{"computer.selftest.reserve", envelope.Request{RequestID: "reserve", OperationID: id, Body: start}},
		{"computer.selftest.start", envelope.Request{RequestID: "start", OperationID: id, Body: start}},
		{"computer.selftest.observe", envelope.Request{RequestID: "observe", Body: observe}},
	}}
}

// selfTestAdmissionProbeStore runs probe, when set, at each durable write and
// read of a self-test: those effects belong after the admission is released.
type selfTestAdmissionProbeStore struct {
	*observationHistoryJournal
	probe func()
}

func (p *selfTestAdmissionProbeStore) hit() {
	if p.probe != nil {
		p.probe()
	}
}

func (p *selfTestAdmissionProbeStore) AdmitSelfTestMarker(ctx context.Context, marker *state.SelfTestMarker) (computerrepo.SelfTestMarkerAdmission, error) {
	p.hit()
	return p.observationHistoryJournal.AdmitSelfTestMarker(ctx, marker)
}

func (p *selfTestAdmissionProbeStore) AdmitSelfTest(ctx context.Context, v *state.SelfTestState) (computerrepo.SelfTestAdmission, error) {
	p.hit()
	return p.observationHistoryJournal.AdmitSelfTest(ctx, v)
}

func (p *selfTestAdmissionProbeStore) LoadSelfTest(ctx context.Context, b state.SelfTestBinding) (*state.SelfTestState, error) {
	p.hit()
	return p.observationHistoryJournal.LoadSelfTest(ctx, b)
}

func (p *selfTestAdmissionProbeStore) SaveSelfTest(ctx context.Context, v *state.SelfTestState) error {
	p.hit()
	return p.observationHistoryJournal.SaveSelfTest(ctx, v)
}

func (p *selfTestAdmissionProbeStore) ListSelfTestMarkers(ctx context.Context, a, b, c string) ([]computerrepo.SelfTestMarkerHistoryEntry, error) {
	p.hit()
	return p.observationHistoryJournal.ListSelfTestMarkers(ctx, a, b, c)
}

func (p *selfTestAdmissionProbeStore) ListSelfTests(ctx context.Context, a, b, c string) ([]computerrepo.SelfTestHistoryEntry, error) {
	p.hit()
	return p.observationHistoryJournal.ListSelfTests(ctx, a, b, c)
}

// effects is every durable, plan and native effect the routes can cause.
func (r *selfTestWireRig) effects() string {
	d := r.store.durablePlanStore
	return fmt.Sprint(d.markerAdmissions, d.admits, d.saves, d.loads, r.plan.calls, r.native.calls, r.journal.admits, r.journal.saves, selftestsvc.Registered(r.s.mutations().selftest))
}

func (r *selfTestWireRig) handle(ctx context.Context, request selfTestWireRequest) (*envelope.Outcome, error) {
	return r.methods[request.method].Handle(ctx, request.Request)
}

// With no usable current slot every self-test route answers store unavailable,
// whatever the request, and causes no durable, plan or native effect.
func TestSelfTestWireRefusesWithoutUsableCurrentSlot(t *testing.T) {
	scenarios := []struct {
		name  string
		setup func(t *testing.T, r *selfTestWireRig) context.Context
	}{
		// No slot is current after an owner stop; its closed origin answers
		// only the owner-stopped health.
		{"no current slot", func(t *testing.T, r *selfTestWireRig) context.Context {
			reason := "owner_stop"
			if _, err := r.s.Close(context.Background(), "owner-stop", wire.ComputerConnectorClose{Binding: connectorEndpointOf(t, r.s).current(t).Endpoint.Binding, Reason: &reason}); err != nil {
				t.Fatal(err)
			}
			return context.Background()
		}},
		{"closing slot", func(t *testing.T, r *selfTestWireRig) context.Context {
			connectorEndpointOf(t, r.s).closeFails(t, r.s)
			return context.Background()
		}},
		{"startup uncertain slot", func(t *testing.T, r *selfTestWireRig) context.Context {
			connectorUncertain(t, r.s)
			return context.Background()
		}},
		{"closed slot", func(t *testing.T, r *selfTestWireRig) context.Context {
			if _, err := r.s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: connectorEndpointOf(t, r.s).current(t).Endpoint.Binding}); err != nil {
				t.Fatal(err)
			}
			return context.Background()
		}},
		{"cancelled context", func(*testing.T, *selfTestWireRig) context.Context {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx
		}},
	}
	for _, scenario := range scenarios {
		for _, name := range selfTestWireMethodNames {
			t.Run(scenario.name+"/"+name, func(t *testing.T) {
				r := newSelfTestWireRig(t)
				ctx := scenario.setup(t, r)
				before := r.effects()
				var request selfTestWireRequest
				for _, candidate := range r.requests {
					if candidate.method == name {
						request = candidate
					}
				}
				out, err := r.handle(ctx, request)
				switch {
				case ctx.Err() != nil:
					// A caller that left before the method began reaches no owner.
					if out != nil || !errors.Is(err, context.Canceled) {
						t.Fatal("a caller that left was answered", out, err)
					}
				case err != nil || out == nil || out.Status != "unavailable" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || len(out.Data) != 0:
					t.Fatal("unusable slot not answered as store unavailable", out, err)
				}
				if r.effects() != before {
					t.Fatal("refused request caused an effect", before, r.effects())
				}
			})
		}
	}
}

// Each route resolves the current slot when it is called: after Close and Open
// the original selection of the closed slot is no longer reservable, and the
// refusal is the self-test's own.
func TestSelfTestWireUsesTheSlotCurrentAtTheRequest(t *testing.T) {
	r := newSelfTestWireRig(t)
	begin, reserve := r.requests[1], r.requests[3]
	if out, err := r.handle(context.Background(), begin); err != nil || out == nil || out.Status != "ok" || r.store.markerAdmissions != 1 {
		t.Fatal("marker admission failed", out, err)
	}
	reconnectMutationFixture(t, r.s, r.open)
	out, err := r.handle(context.Background(), reserve)
	if err != nil || out == nil || out.Status != "refused" || out.Code != "COMPUTER_SELFTEST_UNAVAILABLE" || r.store.durablePlanStore.admits != 0 {
		t.Fatal("selection of the closed slot was reserved", out, err)
	}
}

// Every route waits for the admission. A waiter whose context ends while it
// waits is answered as store unavailable and changes nothing; with a live
// context it proceeds after release, in the order a real self-test uses them.
func TestSelfTestWireWaitsForAdmission(t *testing.T) {
	r := newSelfTestWireRig(t)
	order := []string{"computer.selftest.marker.begin", "computer.selftest.reserve", "computer.selftest.start", "computer.selftest.observe", "computer.selftest.history", "computer.selftest.marker.history"}
	for _, name := range order {
		var request selfTestWireRequest
		for _, candidate := range r.requests {
			if candidate.method == name {
				request = candidate
			}
		}
		connectorGateExercise(t, r.s, name, r.effects, func(ctx context.Context) connectorGateResult {
			out, err := r.handle(ctx, request)
			return connectorGateResult{out: out, err: err}
		}, "outcome unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "outcome ok ")
	}
}

// The admission is held only to resolve the slot. Every durable write and read
// the routes make, and every plan step, runs with the admission free.
func TestSelfTestWireReleasesAdmissionBeforeAnyEffect(t *testing.T) {
	r := newSelfTestWireRig(t)
	var probes []int
	probe := func() { probes = append(probes, connectorAdmissionHeld(r.s)) }
	r.store.probe = probe
	r.store.durablePlanStore.afterLoad = probe
	selftestsvc.SetPlan(r.execution, &admissionProbePlan{durablePlanFake: r.plan, probe: probe}, 4)
	for _, request := range r.requests {
		probes = nil
		out, err := r.handle(context.Background(), request)
		if err != nil || out == nil || out.Status != "ok" {
			t.Fatal(request.method, "failed", out, err)
		}
		if len(probes) == 0 {
			t.Fatal(request.method, "made no effect to witness")
		}
		for _, held := range probes {
			if held != 0 {
				t.Fatal(request.method, "ran an effect under the admission", probes)
			}
		}
	}
}

// admissionProbePlan runs probe at the plan's first step, which runs inside
// start after the slot was resolved.
type admissionProbePlan struct {
	*durablePlanFake
	probe func()
}

func (p *admissionProbePlan) Create(ctx context.Context) selftestsvc.Step {
	p.probe()
	return p.durablePlanFake.Create(ctx)
}

// A malformed request is refused before the admission is taken: with the
// admission held elsewhere it is still answered at once, and identically.
func TestSelfTestWireValidatesBeforeTakingAdmission(t *testing.T) {
	r := newSelfTestWireRig(t)
	version := "4"
	observe := func(generation string) []byte {
		body, _ := json.Marshal(wire.ComputerSelfTestObserve{OperationId: r.id, WorkspaceId: "work", ComputerGeneration: generation, PlanVersion: &version})
		return body
	}
	invalid := []selfTestWireRequest{
		{"computer.selftest.marker.history", envelope.Request{RequestID: "markers", OperationID: "unexpected", Body: r.requests[0].Body}},
		{"computer.selftest.marker.begin", envelope.Request{RequestID: "marker", Body: r.requests[1].Body}},
		{"computer.selftest.history", envelope.Request{RequestID: "history", Body: []byte(`{}`)}},
		{"computer.selftest.reserve", envelope.Request{RequestID: "reserve", OperationID: r.id, Body: []byte(`{"workspaceId":"work"}`)}},
		{"computer.selftest.start", envelope.Request{RequestID: "start", OperationID: r.id, Body: append([]byte(`{"workspaceId":"work",`), r.requests[4].Body[1:]...)}},
		{"computer.selftest.observe", envelope.Request{RequestID: "observe", OperationID: "unexpected", Body: r.requests[5].Body}},
		{"computer.selftest.observe", envelope.Request{RequestID: "observe", Body: observe("0123")}},
		{"computer.selftest.observe", envelope.Request{RequestID: "observe", Body: observe("9007199254740992")}},
	}
	free := make([]string, len(invalid))
	for i, request := range invalid {
		out, err := r.handle(context.Background(), request)
		if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatal(request.method, "invalid request not refused", i, out, err)
		}
		free[i] = out.Status + " " + out.Code
	}
	before := r.effects()
	release, err := r.s.sessionFixture().Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for i, request := range invalid {
		done := make(chan connectorGateResult, 1)
		go func() {
			out, err := r.handle(context.Background(), request)
			done <- connectorGateResult{out: out, err: err}
		}()
		got := connectorGateResultOf(t, request.method, done)
		if got.err != nil || got.out == nil || got.out.Status+" "+got.out.Code != free[i] || connectorGateCount() != 0 {
			t.Fatal(request.method, "invalid request waited for the admission or changed", i, got.out, got.err)
		}
	}
	if r.effects() != before {
		t.Fatal("invalid request caused an effect")
	}
}

// selfTestOnlyStore is the journal with the parent self-test records but
// without the marker or history records.
type selfTestOnlyStore struct {
	*chatMutationJournal
	plan *durablePlanStore
}

func (s *selfTestOnlyStore) AdmitSelfTest(ctx context.Context, v *state.SelfTestState) (computerrepo.SelfTestAdmission, error) {
	return s.plan.AdmitSelfTest(ctx, v)
}

func (s *selfTestOnlyStore) LoadSelfTest(ctx context.Context, b state.SelfTestBinding) (*state.SelfTestState, error) {
	return s.plan.LoadSelfTest(ctx, b)
}

func (s *selfTestOnlyStore) SaveSelfTest(ctx context.Context, v *state.SelfTestState) error {
	return s.plan.SaveSelfTest(ctx, v)
}

// Each self-test route's refusals, with their exact status, code and body.
// Pinned before the routes leave boot: the move keeps every byte.
func TestSelfTestWireRefusalCodesPerMethod(t *testing.T) {
	const other = "00000000-0000-4000-8000-000000000009"
	outcome := func(out *envelope.Outcome, err error) string {
		if err != nil || out == nil {
			return fmt.Sprint("error ", out, err)
		}
		return out.Status + " " + out.Code + " " + string(out.Data)
	}
	body := func(t *testing.T, r *selfTestWireRig, workspace string) []byte {
		t.Helper()
		raw, err := json.Marshal(wire.ComputerSelfTestStart{Publication: r.open.Publication, WorkspaceId: workspace})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	history := func(t *testing.T, workspace string) []byte {
		t.Helper()
		raw, err := json.Marshal(wire.ComputerSelfTestHistoryRequest{WorkspaceId: workspace})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	call := func(r *selfTestWireRig, method string, request envelope.Request) string {
		return outcome(r.handle(context.Background(), selfTestWireRequest{method, request}))
	}
	for _, scenario := range []struct {
		name string
		run  func(t *testing.T, r *selfTestWireRig) []string
		want []string
	}{
		{"marker.begin selection crosses the retained owner", func(t *testing.T, r *selfTestWireRig) []string {
			return []string{call(r, "computer.selftest.marker.begin", envelope.Request{RequestID: "marker", OperationID: r.id, Body: body(t, r, "other")})}
		}, []string{"refused COMPUTER_SELFTEST_UNAVAILABLE "}},
		{"marker.begin without a marker journal", func(t *testing.T, r *selfTestWireRig) []string {
			r.s.mutations().dependencies.Repository = &selfTestOnlyStore{chatMutationJournal: r.journal, plan: r.store.durablePlanStore}
			return []string{outcome(r.handle(context.Background(), r.requests[1]))}
		}, []string{"unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE "}},
		{"marker.begin repeated", func(t *testing.T, r *selfTestWireRig) []string {
			first := outcome(r.handle(context.Background(), r.requests[1]))
			return []string{first[:3], outcome(r.handle(context.Background(), r.requests[1]))}
		}, []string{"ok ", "unknown COMPUTER_SELFTEST_MARKER_UNKNOWN "}},
		{"reserve without a live marker", func(t *testing.T, r *selfTestWireRig) []string {
			return []string{outcome(r.handle(context.Background(), r.requests[3]))}
		}, []string{"refused COMPUTER_SELFTEST_UNAVAILABLE "}},
		{"reserve of an operation never selected", func(t *testing.T, r *selfTestWireRig) []string {
			return []string{call(r, "computer.selftest.reserve", envelope.Request{RequestID: "reserve", OperationID: other, Body: body(t, r, "work")})}
		}, []string{"refused COMPUTER_SELFTEST_UNAVAILABLE "}},
		{"reserve repeated", func(t *testing.T, r *selfTestWireRig) []string {
			marker := outcome(r.handle(context.Background(), r.requests[1]))
			first := outcome(r.handle(context.Background(), r.requests[3]))
			return []string{marker[:3], first[:3], outcome(r.handle(context.Background(), r.requests[3]))}
		}, []string{"ok ", "ok ", "unknown COMPUTER_SELFTEST_RESERVATION_UNKNOWN "}},
		{"start of an operation never selected", func(t *testing.T, r *selfTestWireRig) []string {
			return []string{call(r, "computer.selftest.start", envelope.Request{RequestID: "start", OperationID: other, Body: body(t, r, "work")})}
		}, []string{"refused COMPUTER_SELFTEST_UNAVAILABLE "}},
		{"start without a reservation", func(t *testing.T, r *selfTestWireRig) []string {
			return []string{outcome(r.handle(context.Background(), r.requests[4])), fmt.Sprint(r.plan.calls, r.store.durablePlanStore.admits, r.store.durablePlanStore.saves)}
		}, []string{`ok  {"operationId":"00000000-0000-4000-8000-000000000001","workspaceId":"work","computerGeneration":"3","planVersion":"4","status":"unknown","steps":[]}`, "0 0 0"}},
		{"start repeated after its reservation was consumed", func(t *testing.T, r *selfTestWireRig) []string {
			_, _ = r.handle(context.Background(), r.requests[1])
			_, _ = r.handle(context.Background(), r.requests[3])
			first := outcome(r.handle(context.Background(), r.requests[4]))
			return []string{first[:3], outcome(r.handle(context.Background(), r.requests[4])), fmt.Sprint(r.plan.calls, r.store.durablePlanStore.admits, r.store.durablePlanStore.saves)}
		}, []string{"ok ", `ok  {"operationId":"00000000-0000-4000-8000-000000000001","workspaceId":"work","computerGeneration":"3","planVersion":"4","status":"partial","steps":[{"name":"scratch","status":"pass","operationId":"00000000-0000-4000-8000-000000000001"},{"name":"write","status":"pass","operationId":"00000000-0000-4000-8000-000000000001-st4-write"},{"name":"edit","status":"pass","operationId":"00000000-0000-4000-8000-000000000001-st4-edit"},{"name":"mutation read","status":"pass","operationId":"00000000-0000-4000-8000-000000000001-st4-edit"},{"name":"catalogue","status":"pass","operationId":"00000000-0000-4000-8000-000000000001-st4-catalogue"},{"name":"bootstrap","status":"pass","operationId":"00000000-0000-4000-8000-000000000001-st4-bootstrap"},{"name":"list","status":"pass","operationId":"00000000-0000-4000-8000-000000000001-st4-list"},{"name":"read","status":"pass","operationId":"00000000-0000-4000-8000-000000000001-st4-read"},{"name":"search","status":"pass","operationId":"00000000-0000-4000-8000-000000000001-st4-search"},{"name":"directory search","status":"pass","operationId":"00000000-0000-4000-8000-000000000001-st4-directory-search"},{"name":"cleanup","status":"pass","operationId":"00000000-0000-4000-8000-000000000001"},{"name":"shell","status":"pass","operationId":"00000000-0000-4000-8000-000000000001-st4-quick"},{"name":"shell cancel","status":"pass","operationId":"00000000-0000-4000-8000-000000000001-st4-cancel"},{"name":"git availability","status":"pass","operationId":"00000000-0000-4000-8000-000000000001-st4-git-version"},{"name":"git and hooks","status":"not_tested"}]}`, "14 1 1"}},
		{"observe outside the approved workspaces", func(t *testing.T, r *selfTestWireRig) []string {
			version := "4"
			raw, _ := json.Marshal(wire.ComputerSelfTestObserve{OperationId: r.id, WorkspaceId: "other", ComputerGeneration: r.open.Publication.Generation, PlanVersion: &version})
			return []string{call(r, "computer.selftest.observe", envelope.Request{RequestID: "observe", Body: raw})}
		}, []string{"unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE "}},
		{"history outside the approved workspaces", func(t *testing.T, r *selfTestWireRig) []string {
			return []string{call(r, "computer.selftest.history", envelope.Request{RequestID: "history", Body: history(t, "other")}),
				call(r, "computer.selftest.marker.history", envelope.Request{RequestID: "markers", Body: history(t, "other")})}
		}, []string{"unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE ", "unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE "}},
		{"history whose journal listing fails", func(t *testing.T, r *selfTestWireRig) []string {
			r.store.err = errors.New("controlled listing failure")
			return []string{outcome(r.handle(context.Background(), r.requests[2])), outcome(r.handle(context.Background(), r.requests[0]))}
		}, []string{"unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE ", "unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE "}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			r := newSelfTestWireRig(t)
			if got := scenario.run(t, r); !reflect.DeepEqual(got, scenario.want) {
				t.Fatalf("outcomes changed\n got %q\nwant %q", got, scenario.want)
			}
		})
	}
}
