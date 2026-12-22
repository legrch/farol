package settings

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	"github.com/legrch/farol/transport/desktop"
)

// The real delivery owner over in-memory storage and outcomes; no disk, native
// or provider effect occurs.
const (
	routeProfile   = "00000000-0000-4000-8000-000000000001"
	routeComputer  = "00000000-0000-4000-8000-000000000002"
	routeOperation = "00000000-0000-4000-8000-000000000003"
	routeWorkspace = "00000000-0000-4000-8000-000000000004"
)

type routeStore struct {
	value        delivery.Snapshot
	reads, saves int
	seen         []time.Time
	lost         error
	// refuse answers that one save as not written.
	refuse int
}

func (s *routeStore) Load(ctx context.Context) (delivery.Snapshot, error) {
	s.reads++
	until, _ := ctx.Deadline()
	s.seen = append(s.seen, until)
	v := s.value
	if v.Pending != nil {
		p := *v.Pending
		v.Pending = &p
	}
	return v, s.lost
}
func (s *routeStore) CompareAndSet(_ context.Context, c delivery.Change) (delivery.SaveResult, error) {
	s.saves++
	if s.saves == s.refuse {
		return delivery.SaveResult{Publication: delivery.NotWritten}, nil
	}
	s.value.Revision++
	s.value.Pending = c.Next
	s.value.VerificationInvalidated = s.value.VerificationInvalidated || c.InvalidateVerification
	v := s.value
	return delivery.SaveResult{Publication: delivery.Committed, Readback: &v}, nil
}

type routeOutcomes struct {
	store *routeStore
	phase string
	// published overrides the durable publication of each outcome.
	published string
	requests  []delivery.EditRequest
}

func (o *routeOutcomes) result() *delivery.Response {
	p := o.store.value.Pending
	out := &delivery.Response{OperationID: p.OperationID, WorkspaceID: p.WorkspaceID, ComputerGeneration: p.ComputerGeneration, Phase: o.phase, Publication: "durable"}
	if o.published != "" {
		out.Publication = o.published
	}
	if o.phase == "outcome_unknown" {
		out.Failure = &delivery.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}
	}
	if o.phase == "completed" {
		before := p.BeforeSHA256
		out.Receipt = &delivery.EffectReceipt{Operation: "edit", RelativePath: p.RelativePath, Bytes: 12, Replacements: 1, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)}
	}
	return out
}
func (o *routeOutcomes) Execute(_ context.Context, _ delivery.Selection, r delivery.EditRequest) (*delivery.Response, error) {
	o.requests = append(o.requests, r)
	return o.result(), nil
}
func (o *routeOutcomes) Observe(context.Context, delivery.Selection, delivery.Observation) (*delivery.Response, error) {
	return o.result(), nil
}

type routeClock struct{}

func (routeClock) Now() time.Time { return time.Unix(1791100800, 0) }

func deliveryRoute(t *testing.T) (Delivery, *routeStore, *routeOutcomes, wire.SettingsDeliveryApply) {
	t.Helper()
	identity := delivery.Identity{ProfileID: routeProfile, OwnerID: "owner", ComputerID: routeComputer, Generation: 3}
	store := &routeStore{value: delivery.Snapshot{Revision: 8, Current: identity}}
	outcomes := &routeOutcomes{store: store, phase: "completed"}
	owner, err := delivery.NewDelivery(delivery.DeliveryDependencies{Identity: identity, Gate: &sync.Mutex{}, ServiceGate: &sync.Mutex{}, Store: store, Outcomes: outcomes, Clock: routeClock{}, NewID: desktop.NewID})
	if err != nil {
		t.Fatal(err)
	}
	return Delivery{Owner: owner}, store, outcomes, wire.SettingsDeliveryApply{DeadlineMillis: strconv.FormatInt(time.Now().Add(10*time.Second).UnixMilli(), 10), Request: wire.ComputerSettingsEditRequest{
		Publication: wire.ComputerAuthorityPublication{Fence: "2", StoreRevision: "3", SettingsRevision: "4", Generation: "3", ApprovalDigest: strings.Repeat("c", 64), PublishOperationId: "publish"},
		WorkspaceId: routeWorkspace, RelativePath: "note.md", ExpectedSHA256: strings.Repeat("a", 64), Edits: []wire.ComputerTextEdit{{OldText: "old", NewText: "new"}}}}
}
func retainedPending(in wire.SettingsDeliveryApply) delivery.Pending {
	return delivery.Pending{Backend: "go-owner-v2", OperationID: routeOperation, ProfileID: routeProfile, WorkspaceID: in.Request.WorkspaceId, RelativePath: in.Request.RelativePath, ComputerGeneration: 3, BeforeSHA256: in.Request.ExpectedSHA256, SubmittedAt: "2026-10-04T00:00:00.123456789Z"}
}
func routeData[T any](t *testing.T, a Delivery, method, operation string, body any) T {
	t.Helper()
	raw, _ := json.Marshal(body)
	out, err := a.Methods()[method].Handle(context.Background(), desktop.Request{OperationID: operation, Body: raw})
	var value T
	if err != nil || out.Status != "ok" || json.Unmarshal(out.Data, &value) != nil {
		t.Fatalf("%s %+v %v", method, out, err)
	}
	return value
}

func TestDeliveryRoutesMapTheOriginalEditUnderTheAdvertisedDeadline(t *testing.T) {
	a, store, outcomes, in := deliveryRoute(t)
	until, _ := strconv.ParseInt(in.DeadlineMillis, 10, 64)
	applied := routeData[wire.SettingsDeliveryResult](t, a, "computer.settings.delivery.apply", routeOperation, in)
	if applied.State != "offered" || applied.ReceiptId == nil || *applied.Retention != "durable" || applied.Result.Receipt.Bytes != "12" || applied.Result.ComputerGeneration != "3" {
		t.Fatalf("%+v", applied)
	}
	if !reflect.DeepEqual(applied.Pending, *PendingToWire(store.value.Pending)) {
		t.Fatal("pending crossed", applied.Pending)
	}
	want := delivery.EditRequest{WorkspaceID: routeWorkspace, Operation: delivery.Edit{RelativePath: "note.md", ExpectedSHA256: in.Request.ExpectedSHA256, Edits: []delivery.TextEdit{{OldText: "old", NewText: "new"}}}, Authority: publicationFromWire(in.Request.Publication)}
	if len(outcomes.requests) != 1 || !reflect.DeepEqual(outcomes.requests[0], want) {
		t.Fatalf("dispatched %+v", outcomes.requests)
	}
	again := routeData[wire.SettingsDeliveryResult](t, a, "computer.settings.delivery.observe", "observe", wire.SettingsDeliveryObserve{DeadlineMillis: in.DeadlineMillis, Pending: applied.Pending})
	if !reflect.DeepEqual(again, applied) {
		t.Fatal("offer changed", again)
	}
	got := routeData[wire.SettingsDeliveryACKResult](t, a, "computer.settings.delivery.ack", "ack", wire.SettingsDeliveryACK{DeadlineMillis: in.DeadlineMillis, ReceiptId: *applied.ReceiptId, Pending: applied.Pending})
	if !got.Acknowledged || got.ReceiptId != *applied.ReceiptId || got.Pending != applied.Pending || store.saves != 2 {
		t.Fatalf("%+v", got)
	}
	if len(store.seen) == 0 {
		t.Fatal("no storage read")
	}
	for _, seen := range store.seen {
		if seen.UnixMilli() != until {
			t.Fatal("storage ran outside the advertised deadline", seen)
		}
	}
}

func TestDeliveryRoutesDiscloseAPreparedOutcomeAsPendingAndMemoryOnly(t *testing.T) {
	a, store, outcomes, in := deliveryRoute(t)
	pending := retainedPending(in)
	store.value.Pending = &pending
	outcomes.phase = "prepared"
	out, err := a.Observe(context.Background(), wire.SettingsDeliveryObserve{Pending: *PendingToWire(&pending)})
	if err != nil || !reflect.DeepEqual(out, &wire.SettingsDeliveryResult{State: "pending", Pending: *PendingToWire(&pending)}) {
		t.Fatalf("prepared %+v %v", out, err)
	}
	offered, err := offerToWire(delivery.Offer{Pending: pending, ReceiptID: "receipt", Retention: delivery.MemoryOnly, Outcome: &delivery.Response{OperationID: pending.OperationID, WorkspaceID: pending.WorkspaceID, ComputerGeneration: 3, Phase: "outcome_unknown", Publication: "memory_only",
		Failure: &delivery.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}}})
	if err != nil || offered.State != "offered" || *offered.Retention != "memory_only" || *offered.ReceiptId != "receipt" {
		t.Fatalf("memory only %+v %v", offered, err)
	}
}

// A pending the wire shape would refuse names nothing: it is invalid, and on
// Observe only after the owner's own freeze and first load have answered.
func TestDeliveryRoutesRefuseAnUnreadablePending(t *testing.T) {
	a, store, _, in := deliveryRoute(t)
	pending := retainedPending(in)
	unreadable := *PendingToWire(&pending)
	unreadable.ComputerGeneration = "x"
	store.lost = errors.New("lost load")
	if _, err := a.Observe(context.Background(), wire.SettingsDeliveryObserve{Pending: unreadable}); err != store.lost {
		t.Fatal(err)
	}
	a, store, _, _ = deliveryRoute(t)
	if _, err := a.Observe(context.Background(), wire.SettingsDeliveryObserve{Pending: unreadable}); !errors.Is(err, delivery.ErrInvalid) || store.saves != 0 {
		t.Fatal(err)
	}
	if out, err := a.Acknowledge(context.Background(), wire.SettingsDeliveryACK{ReceiptId: "receipt", Pending: unreadable}); out != nil || !errors.Is(err, delivery.ErrInvalid) {
		t.Fatal(out, err)
	}
}

func TestDeliveryMethodsRefuseBeforeAnyEffect(t *testing.T) {
	a, store, outcomes, in := deliveryRoute(t)
	methods := a.Methods()
	pending := retainedPending(in)
	soon := in.DeadlineMillis
	bodies := map[string]func(deadline string) any{
		"computer.settings.delivery.apply": func(d string) any { return wire.SettingsDeliveryApply{DeadlineMillis: d, Request: in.Request} },
		"computer.settings.delivery.observe": func(d string) any {
			return wire.SettingsDeliveryObserve{DeadlineMillis: d, Pending: *PendingToWire(&pending)}
		},
		"computer.settings.delivery.ack": func(d string) any {
			return wire.SettingsDeliveryACK{DeadlineMillis: d, ReceiptId: "00000000000000000000000000000001", Pending: *PendingToWire(&pending)}
		},
	}
	if len(methods) != len(bodies) {
		t.Fatal("method set", len(methods))
	}
	call := func(method, operation string, body []byte) string {
		t.Helper()
		out, err := methods[method].Handle(context.Background(), desktop.Request{OperationID: operation, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return out.Status + " " + out.Code
	}
	for method, body := range bodies {
		if !methods[method].Concurrent {
			t.Fatal("serialized", method)
		}
		valid, _ := json.Marshal(body(soon))
		expired, _ := json.Marshal(body("1"))
		oversized := append(append([]byte{}, valid...), []byte(strings.Repeat(" ", 512*1024))...)
		duplicate := append([]byte(`{"deadlineMillis":"1",`), valid[1:]...)
		for name, got := range map[string]string{
			"operation": call(method, "", valid),
			"oversized": call(method, "call", oversized),
			"duplicate": call(method, "call", duplicate),
			"shape":     call(method, "call", []byte(`{}`)),
			"deadline":  call(method, "call", expired),
		} {
			if got != "refused invalid_ingress_request" {
				t.Fatal(method, name, got)
			}
		}
	}
	if store.reads != 0 || store.saves != 0 || len(outcomes.requests) != 0 {
		t.Fatal("refused request reached the application")
	}
	// An application refusal keeps its own code through the route.
	ack, _ := json.Marshal(bodies["computer.settings.delivery.ack"](soon))
	if got := call("computer.settings.delivery.ack", "call", ack); got != "refused settings_delivery_invalid" {
		t.Fatal(got)
	}
}

// The edit already ran when the verification invalidation is refused, so the
// host must not read the Apply as never dispatched.
func TestDeliveryRoutesReportAFailureAfterDispatchAsUnknown(t *testing.T) {
	for _, step := range []struct {
		refuse, dispatched int
		status             string
	}{{1, 0, "refused"}, {2, 1, "unknown"}} {
		a, store, outcomes, in := deliveryRoute(t)
		store.refuse, outcomes.phase, outcomes.published = step.refuse, "outcome_unknown", "memory_only"
		raw, _ := json.Marshal(in)
		apply := func() *desktop.Outcome {
			t.Helper()
			out, err := a.Methods()["computer.settings.delivery.apply"].Handle(context.Background(), desktop.Request{OperationID: routeOperation, Body: raw})
			if err != nil || out.Data != nil || len(outcomes.requests) != step.dispatched || (store.value.Pending != nil) != (step.dispatched == 1) || store.saves != step.refuse {
				t.Fatalf("%+v %v saves %d", out, err, store.saves)
			}
			return out
		}
		if out := apply(); out.Status != step.status || out.Code != "settings_delivery_not_written" {
			t.Fatalf("%+v", out)
		}
		// A repeat never dispatches again.
		if out := apply(); out.Status != "refused" || out.Code != "settings_delivery_attempt_consumed" {
			t.Fatalf("%+v", out)
		}
	}
}

// The delivery owner's dispatch and read reach the mutation owner under the
// original operation, and its answer or failure comes back unchanged.
func TestOutcomesReachTheOriginalEdit(t *testing.T) {
	_, _, _, in := deliveryRoute(t)
	ctx := context.Background()
	cause := errors.New("cause")
	var edited, read []string
	o := Outcomes{
		Edit: func(_ context.Context, operation string, got wire.ComputerSettingsEditRequest) (*wire.ComputerSettingsMutationResponse, error) {
			edited = append(edited, operation)
			if !reflect.DeepEqual(got, in.Request) {
				t.Fatalf("dispatched %+v", got)
			}
			return nil, cause
		},
		Read: func(_ context.Context, got wire.ComputerSettingsMutationRead) (*wire.ComputerSettingsMutationResponse, error) {
			read = append(read, got.OperationId+" "+got.WorkspaceId+" "+got.RelativePath+" "+got.ComputerGeneration)
			return &wire.ComputerSettingsMutationResponse{OperationId: got.OperationId, WorkspaceId: got.WorkspaceId, ComputerGeneration: got.ComputerGeneration, Phase: "completed", Publication: "durable"}, nil
		},
	}
	selected := delivery.Selection{OperationID: routeOperation, ComputerGeneration: 3}
	request := delivery.EditRequest{WorkspaceID: routeWorkspace, Authority: publicationFromWire(in.Request.Publication),
		Operation: delivery.Edit{RelativePath: "note.md", ExpectedSHA256: in.Request.ExpectedSHA256, Edits: []delivery.TextEdit{{OldText: "old", NewText: "new"}}}}
	if out, err := o.Execute(ctx, selected, request); out != nil || err != cause || !reflect.DeepEqual(edited, []string{routeOperation}) {
		t.Fatal(out, err, edited)
	}
	out, err := o.Observe(ctx, selected, delivery.Observation{WorkspaceID: routeWorkspace, RelativePath: "note.md"})
	if err != nil || out.OperationID != routeOperation || out.ComputerGeneration != 3 || out.Phase != "completed" || !reflect.DeepEqual(read, []string{routeOperation + " " + routeWorkspace + " note.md 3"}) {
		t.Fatal(out, err, read)
	}
}
