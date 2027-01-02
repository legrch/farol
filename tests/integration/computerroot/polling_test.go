package computerroot_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/mapping"
)

// Actual boot mapping/owner with injected journal/endpoint; no socket or provider.
func TestPollingIsHostOnlyCurrentBoundReadWithoutPublication(t *testing.T) {
	s, j, _, endpoint, input := newConnectorFixture(t)
	opened := connectorOpen(t, s, "open", input)
	if _, ok := endpoint.methods["computer.connector.polling"]; ok {
		t.Fatal("external endpoint gained host metric input")
	}
	method := s.Methods()["computer.connector.polling"]
	call := func(in wire.ComputerConnectorPollingRequest, op string) (*envelope.Outcome, error) {
		t.Helper()
		raw, _ := json.Marshal(in)
		out, err := method.Handle(context.Background(), envelope.Request{
			Body:        raw,
			OperationID: op,
		})
		return out, err
	}
	now := s.Clock.Now().UnixMilli()
	last := pollingString(uint64(now - 1000))
	cycles := "10"
	query := wire.ComputerConnectorPollingRequest{
		Binding: opened.Endpoint.Binding,
		Samples: wire.ComputerConnectorPollingSamples{
			Cycles:            &cycles,
			LastSuccessMillis: &last,
		},
	}
	out, err := call(query, "")
	if err != nil || out == nil || out.Status != "ok" || wire.Validate("ComputerConnectorPollingState", out.Data) != nil {
		t.Fatal(out)
	}
	var view wire.ComputerConnectorPollingState
	if json.Unmarshal(out.Data, &view) != nil || view.State != "recent" || view.Binding != opened.Endpoint.Binding || view.AgeSeconds == nil || *view.AgeSeconds != "1" {
		t.Fatal(view)
	}
	if j.publications != 1 || j.withdrawals != 0 {
		t.Fatal("query wrote journal")
	}
	query.Binding.RuntimeId = "crossed"
	if out, err := call(query, ""); err == nil && out != nil && out.Status == "ok" {
		t.Fatal("crossed runtime accepted")
	}
	query.Binding = opened.Endpoint.Binding
	if out, err := call(query, "invented-effect"); err == nil && out != nil && out.Status == "ok" {
		t.Fatal("operation id accepted for read")
	}
}

func pollingString(number uint64) string { return *pollingDecimal(&number) }

func pollingCall(t *testing.T, s *computerConnector, ctx context.Context, request wire.ComputerConnectorPollingRequest, operation string) (*envelope.Outcome, error) {
	t.Helper()
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if ctx == nil {
		// No pipe has a call without a context: the session itself refuses it.
		_, err := s.Service.Polling(ctx, capabilityport.ConnectionPollingParams{
			Binding:           mapping.BindingFromWire(request.Binding),
			Cycles:            nil,
			Failures:          nil,
			LastSuccessMillis: nil,
		})
		return nil, err
	}
	return s.Methods()["computer.connector.polling"].Handle(ctx, envelope.Request{
		Body:        raw,
		OperationID: operation,
	})
}

func pollingRead(t *testing.T, s *computerConnector, request wire.ComputerConnectorPollingRequest) wire.ComputerConnectorPollingState {
	t.Helper()
	out, err := pollingCall(t, s, context.Background(), request, "")
	if err != nil || out == nil || out.Status != "ok" || wire.Validate("ComputerConnectorPollingState", out.Data) != nil {
		t.Fatalf("polling read = %+v, %v", out, err)
	}
	var got wire.ComputerConnectorPollingState
	if err := json.Unmarshal(out.Data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Binding != request.Binding {
		t.Fatal("polling response crossed the request binding")
	}
	return got
}

func pollingSamples(cycles, errs, last *string) wire.ComputerConnectorPollingSamples {
	return wire.ComputerConnectorPollingSamples{
		Cycles:            cycles,
		Errors:            errs,
		LastSuccessMillis: last,
	}
}

func pollingText(value uint64) *string { return pollingDecimal(&value) }

func pollingDecimal(value *uint64) *string {
	if value == nil {
		return nil
	}
	text := strconv.FormatUint(*value, 10)
	return &text
}

// The samples map to the wire state exactly: no last success is unknown, zero
// is no success, a last success is recent up to 90 seconds and stale after, a
// future one is unknown without an age, and absent counters stay absent.
func TestPollingMapsSamplesToTheWireState(t *testing.T) {
	s, _, _, _, input := newConnectorFixture(t)
	opened := connectorOpen(t, s, "open", input)
	now := uint64(s.Clock.Now().UnixMilli())
	for _, test := range []struct {
		name    string
		samples wire.ComputerConnectorPollingSamples
		state   string
		cycles  *string
		errors  *string
		age     *string
	}{
		{"nothing sampled", pollingSamples(nil, nil, nil), "unknown", nil, nil, nil},
		{"counters only", pollingSamples(pollingText(7), pollingText(0), nil), "unknown", pollingText(7), pollingText(0), nil},
		{"no success", pollingSamples(nil, nil, pollingText(0)), "no_success", nil, nil, nil},
		{"success a second ago", pollingSamples(pollingText(10), pollingText(2), pollingText(now-1000)), "recent", pollingText(10), pollingText(2), pollingText(1)},
		{"success at 90 seconds", pollingSamples(nil, nil, pollingText(now-90_000)), "recent", nil, nil, pollingText(90)},
		{"success past 90 seconds", pollingSamples(nil, nil, pollingText(now-90_001)), "stale", nil, nil, pollingText(90)},
		{"success in the future", pollingSamples(nil, nil, pollingText(now+1)), "unknown", nil, nil, nil},
		{"largest accepted counter", pollingSamples(pollingText(1<<53-1), nil, nil), "unknown", pollingText(1<<53 - 1), nil, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := pollingRead(t, s, wire.ComputerConnectorPollingRequest{
				Binding: opened.Endpoint.Binding,
				Samples: test.samples,
			})
			want := wire.ComputerConnectorPollingState{
				Binding:          opened.Endpoint.Binding,
				State:            test.state,
				ObservedAtMillis: strconv.FormatUint(now, 10),
				Cycles:           test.cycles,
				Errors:           test.errors,
				AgeSeconds:       test.age,
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("polling = %+v; want %+v", got, want)
			}
		})
	}
}

// Each refusal of a well-formed polling request answers at its own layer with
// its own shape and code, changes nothing and leaves the admission free. An
// over-limit sample is the owner's refusal, reached only for a current slot.
func TestPollingRefusalsKeepTheirLayerAndCode(t *testing.T) {
	type arrange func(t *testing.T, s *computerConnector, q *wire.ComputerConnectorPollingRequest, ctx *context.Context)
	foreign := func(change func(*wire.ComputerConnectorBinding)) arrange {
		return func(_ *testing.T, _ *computerConnector, q *wire.ComputerConnectorPollingRequest, _ *context.Context) {
			change(&q.Binding)
		}
	}
	oversize := func(_ *testing.T, _ *computerConnector, q *wire.ComputerConnectorPollingRequest, _ *context.Context) {
		q.Samples.Cycles = pollingText(1 << 53)
	}
	for _, test := range []struct {
		name    string
		want    observeShape
		arrange arrange
	}{
		{"foreign build", observeUnavailable, foreign(func(b *wire.ComputerConnectorBinding) { b.BuildId = "foreign" })},
		{"foreign profile", observeUnavailable, foreign(func(b *wire.ComputerConnectorBinding) { b.ProfileId = "foreign" })},
		{"foreign backend", observeUnavailable, foreign(func(b *wire.ComputerConnectorBinding) { b.BackendGeneration = "foreign" })},
		{"foreign runtime", observeUnavailable, foreign(func(b *wire.ComputerConnectorBinding) { b.RuntimeId = "foreign" })},
		{"foreign connector generation", observeUnavailable, foreign(func(b *wire.ComputerConnectorBinding) { b.ConnectorGeneration = "1" })},
		{"no slot", observeUnavailable, func(*testing.T, *computerConnector, *wire.ComputerConnectorPollingRequest, *context.Context) {}},
		{"ordinary close", observeUnavailable, func(t *testing.T, s *computerConnector, q *wire.ComputerConnectorPollingRequest, ctx *context.Context) {
			if _, err := s.Close(*ctx, "close", wire.ComputerConnectorClose{Binding: q.Binding}); err != nil {
				t.Fatal(err)
			}
		}},
		{"owner stop close is not an owner-stopped poll", observeUnavailable, func(t *testing.T, s *computerConnector, q *wire.ComputerConnectorPollingRequest, ctx *context.Context) {
			reason := "owner_stop"
			if _, err := s.Close(*ctx, "close", wire.ComputerConnectorClose{
				Binding: q.Binding,
				Reason:  &reason,
			}); err != nil {
				t.Fatal(err)
			}
		}},
		{"closing slot with its own binding", observeUnavailable, func(t *testing.T, s *computerConnector, _ *wire.ComputerConnectorPollingRequest, _ *context.Context) {
			connectorEndpointOf(t, s).closeFails(t, s)
		}},
		{"uncertain slot with its own binding", observeUnavailable, func(t *testing.T, s *computerConnector, q *wire.ComputerConnectorPollingRequest, _ *context.Context) {
			q.Binding = connectorUncertain(t, s).Endpoint.Binding
		}},
		{"nil context", observeUnavailable, func(_ *testing.T, _ *computerConnector, _ *wire.ComputerConnectorPollingRequest, ctx *context.Context) {
			*ctx = nil
		}},
		{"ended context", observeUnavailable, func(_ *testing.T, _ *computerConnector, _ *wire.ComputerConnectorPollingRequest, ctx *context.Context) {
			ended, cancel := context.WithCancel(*ctx)
			cancel()
			*ctx = ended
		}},
		{"withdrawn owner", observeOwnerRefused, func(t *testing.T, s *computerConnector, _ *wire.ComputerConnectorPollingRequest, _ *context.Context) {
			if err := connectorSlotHandle(t, s).Attachment().Owner.Withdraw(context.Background()); err != nil {
				t.Fatal(err)
			}
		}},
		{"authority fence", observeOwnerRefused, func(_ *testing.T, s *computerConnector, _ *wire.ComputerConnectorPollingRequest, _ *context.Context) {
			s.root.rootState().Withdraw()
		}},
		{"unknown effect", observeOwnerRefused, func(_ *testing.T, s *computerConnector, _ *wire.ComputerConnectorPollingRequest, _ *context.Context) {
			s.root.rootState().Cross()
		}},
		{"ended backend lifetime", observeOwnerRefused, func(_ *testing.T, s *computerConnector, _ *wire.ComputerConnectorPollingRequest, _ *context.Context) {
			s.Cancel()
		}},
		{"sample past the safe integer", observeOwnerRefused, oversize},
		{"sample past the safe integer without a slot", observeUnavailable, oversize},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, j, _, endpoint, input := newConnectorFixture(t)
			var opened *wire.ComputerConnectorOpened
			if strings.HasSuffix(test.name, "no slot") || strings.HasSuffix(test.name, "without a slot") {
				// The connector never opened; the binding is another
				// connector's.
				other, _, _, _, otherInput := newConnectorFixture(t)
				opened = connectorOpen(t, other, "open", otherInput)
			} else {
				opened = connectorOpen(t, s, "open", input)
			}
			request := wire.ComputerConnectorPollingRequest{
				Binding: opened.Endpoint.Binding,
				Samples: pollingSamples(pollingText(1), nil, nil),
			}
			ctx := context.Background()
			test.arrange(t, s, &request, &ctx)
			before := observeStateOf(s, j, endpoint)
			out, err := pollingCall(t, s, ctx, request, "")
			requireObserveShape(t, out, err, test.want)
			if after := observeStateOf(s, j, endpoint); !observeStateEqual(before, after) || connectorAdmissionHeld(s) != 0 {
				t.Fatal("a refused polling read changed state or kept the admission")
			}
		})
	}
}

// A polling read is not a transition: it changes no slot, flag, check state,
// closed origin, retained participant, attempt window or journal.
func TestPollingReadChangesNoConnectorState(t *testing.T) {
	s, j, _, endpoint, input := newConnectorFixture(t)
	opened := connectorOpen(t, s, "open", input)
	before := observeStateOf(s, j, endpoint)
	for i := 0; i < 2; i++ {
		pollingRead(t, s, wire.ComputerConnectorPollingRequest{
			Binding: opened.Endpoint.Binding,
			Samples: pollingSamples(pollingText(3), pollingText(1), pollingText(uint64(s.Clock.Now().UnixMilli())-5000)),
		})
		if after := observeStateOf(s, j, endpoint); !observeStateEqual(before, after) {
			t.Fatalf("polling read changed state: before %+v after %+v", before, after)
		}
	}
}

// The wire is validated and every sample converted before the admission is
// taken: with the admission held by another caller and a context that ends
// shortly after, an invalid request still answers its own refusal, while a
// valid one is refused for the admission.
func TestPollingValidatesTheWireBeforeTheAdmission(t *testing.T) {
	s, _, _, _, input := newConnectorFixture(t)
	opened := connectorOpen(t, s, "open", input)
	good := wire.ComputerConnectorPollingRequest{
		Binding: opened.Endpoint.Binding,
		Samples: pollingSamples(pollingText(1), pollingText(2), pollingText(3)),
	}
	raw := mustHealthJSON(t, good)
	binding := string(mustHealthJSON(t, opened.Endpoint.Binding))
	release, err := s.hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if connectorAdmissionHeld(s) == 1 {
			release()
		}
	})
	for _, test := range []struct {
		name      string
		operation string
		body      []byte
	}{
		{"operation id", "invented", raw},
		{"malformed JSON", "", []byte("{")},
		{"trailing JSON", "", append(append([]byte{}, raw...), []byte(" {}")...)},
		{"duplicate key", "", append([]byte(`{"binding":`+binding+`,`), raw[1:]...)},
		{"unknown field", "", append([]byte(`{"ownerStopped":true,`), raw[1:]...)},
		{"missing samples", "", []byte(`{"binding":` + binding + `}`)},
		{"null counter", "", []byte(`{"binding":` + binding + `,"samples":{"cycles":null}}`)},
		{"counter not a decimal", "", []byte(`{"binding":` + binding + `,"samples":{"cycles":"1.5"}}`)},
		{"negative counter", "", []byte(`{"binding":` + binding + `,"samples":{"errors":"-1"}}`)},
		{"empty counter", "", []byte(`{"binding":` + binding + `,"samples":{"lastSuccessMillis":""}}`)},
		{"cycles past uint64", "", []byte(`{"binding":` + binding + `,"samples":{"cycles":"18446744073709551616"}}`)},
		{"errors past uint64", "", []byte(`{"binding":` + binding + `,"samples":{"errors":"18446744073709551616"}}`)},
		{"last success past uint64", "", []byte(`{"binding":` + binding + `,"samples":{"lastSuccessMillis":"18446744073709551616"}}`)},
		{"empty body", "", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
			defer cancel()
			out, err := s.Methods()["computer.connector.polling"].Handle(ctx, envelope.Request{
				Body:        test.body,
				OperationID: test.operation,
			})
			requireObserveShape(t, out, err, observeInvalid)
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	out, err := pollingCall(t, s, ctx, good, "")
	requireObserveShape(t, out, err, observeUnavailable)
	release()
	pollingRead(t, s, good)
}

// NF-1512-SCOPE: after Close and Open the new slot is current; a request that
// names the old slot is refused although its samples are exactly those a
// current read carries.
func TestPollingRefusesTheOldSlotAfterCloseAndOpen(t *testing.T) {
	for _, mode := range []string{"ordinary close", "owner stop close"} {
		t.Run(mode, func(t *testing.T) {
			s, j, _, endpoint, input := newConnectorFixture(t)
			first := connectorOpen(t, s, "open", input)
			samples := pollingSamples(pollingText(4), pollingText(1), pollingText(uint64(s.Clock.Now().UnixMilli())-2000))
			old := wire.ComputerConnectorPollingRequest{
				Binding: first.Endpoint.Binding,
				Samples: samples,
			}
			pollingRead(t, s, old)
			closeRequest := wire.ComputerConnectorClose{Binding: first.Endpoint.Binding}
			if mode == "owner stop close" {
				reason := "owner_stop"
				closeRequest.Reason = &reason
			}
			if _, err := s.Close(context.Background(), "close", closeRequest); err != nil {
				t.Fatal(err)
			}
			input.RuntimeId, input.ConnectorGeneration = "next-runtime", "9007199254740994"
			second := connectorOpen(t, s, "reopen", input)
			before := observeStateOf(s, j, endpoint)
			out, err := pollingCall(t, s, context.Background(), old, "")
			requireObserveShape(t, out, err, observeUnavailable)
			if after := observeStateOf(s, j, endpoint); !observeStateEqual(before, after) {
				t.Fatal("the stale read changed state")
			}
			if got := pollingRead(t, s, wire.ComputerConnectorPollingRequest{
				Binding: second.Endpoint.Binding,
				Samples: samples,
			}); got.State != "recent" {
				t.Fatalf("the current slot does not read: %+v", got)
			}
		})
	}
}

// The admission span: wire validation before it; the owner's observation
// under it; free again when the handler returns.
func TestPollingEffectsRunUnderTheAdmissionAndItIsReleasedOnReturn(t *testing.T) {
	s, _, probe, _ := observeMutationFixture(t)
	binding := connectorEndpointOf(t, s).current(t).Endpoint.Binding
	probe.armed = true
	pollingRead(t, s, wire.ComputerConnectorPollingRequest{
		Binding: binding,
		Samples: pollingSamples(nil, nil, nil),
	})
	probe.armed = false
	if !reflect.DeepEqual(probe.held, []int{1}) {
		t.Fatalf("clock reads of the owner's observation held the admission as %v; want [1]", probe.held)
	}
	if connectorAdmissionHeld(s) != 0 {
		t.Fatal("the admission outlived the handler")
	}
}
