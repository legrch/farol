package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

// verificationFailedNative fails every inspection while fail is set, with
// code when one is given. It is the root's native before Open, so the slot's
// route inspects through it.
type verificationFailedNative struct {
	*workspacefixture.Settings
	fail bool
	code string
}

func (n *verificationFailedNative) Inspect(ctx context.Context, request clientport.ListRequest) (*clientport.DirectoryBinding, error) {
	if !n.fail {
		return n.Settings.Inspect(ctx, request)
	}
	_, _ = n.Settings.Inspect(ctx, request)
	if n.code != "" {
		return nil, authority.Fail(n.code, "native-workspace")
	}
	return nil, errors.New("native result unavailable")
}

func verificationInvoke(t *testing.T, method envelope.Method, body any) (*envelope.Outcome, error) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return method.Handle(context.Background(), envelope.Request{
		RequestID: "probe",
		Body:      raw,
	})
}

func verificationOpen(t *testing.T) (*computerConnector, *connectorJournalFixture, *workspacefixture.Settings, *wire.ComputerConnectorOpened) {
	t.Helper()
	s, journal, native, _, input := newConnectorFixture(t)
	return s, journal, native, connectorOpen(t, s, "open", input)
}

func verificationState(t *testing.T, out *envelope.Outcome, err error) wire.ComputerConnectorVerificationState {
	t.Helper()
	if err != nil || out == nil || out.Status != "ok" {
		t.Fatalf("verification failed: %+v %v", out, err)
	}
	if err := wire.Validate("ComputerConnectorVerificationState", out.Data); err != nil {
		t.Fatal(err)
	}
	var state wire.ComputerConnectorVerificationState
	if err := json.Unmarshal(out.Data, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

// checkNativeFixture is one opened connector slot.
type checkNativeFixture struct {
	t        *testing.T
	s        *computerConnector
	journal  *connectorJournalFixture
	native   *workspacefixture.Settings
	endpoint *connectorEndpointFixture
	input    wire.ComputerConnectorOpen
	opened   *wire.ComputerConnectorOpened
}

func newCheckNativeFixture(t *testing.T) *checkNativeFixture {
	t.Helper()
	previous := BuildID
	BuildID = strings.Repeat("b", 64)
	t.Cleanup(func() { BuildID = previous })
	s, journal, native, endpoint, input := newConnectorFixture(t)
	opened := connectorOpen(t, s, "open", input)
	t.Cleanup(func() { _ = s.Shutdown() })
	return &checkNativeFixture{
		t:        t,
		s:        s,
		journal:  journal,
		native:   native,
		endpoint: endpoint,
		input:    input,
		opened:   opened,
	}
}

// closeFails leaves the slot current and closing after a Close its
// endpoint failed.
func (f *checkNativeFixture) closeFails() {
	f.t.Helper()
	f.endpoint.closeFails(f.t, f.s)
}

// uncertain closes the slot and opens the next one startup-uncertain.
func (f *checkNativeFixture) uncertain() {
	f.t.Helper()
	f.close()
	in := f.input
	in.RuntimeId = "runtime-uncertain"
	f.opened = f.endpoint.openUncertain(f.t, f.s, "reopen-uncertain", in)
}

// unadmitted runs call while the test holds the connector admission: the
// call must decide without waiting for it.
func (f *checkNativeFixture) unadmitted(call func(context.Context) error) error {
	f.t.Helper()
	release, err := f.s.hold(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	defer release()
	done := make(chan error, 1)
	go func() { done <- call(context.Background()) }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		f.t.Fatal("the call waited for the admission")
	}
	return nil
}

// outcomeClass names a handler result the way the pins compare it.
func outcomeClass(out *envelope.Outcome, err error) string {
	if err != nil || out == nil {
		return fmt.Sprintf("failure %v", err)
	}
	return out.Status + " " + out.Code
}

// close closes the current slot through the host Close.
func (f *checkNativeFixture) close() {
	f.t.Helper()
	if _, err := f.s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: f.opened.Endpoint.Binding}); err != nil {
		f.t.Fatal(err)
	}
}

// checkInvoke calls a handler with ctx, an operation ID and body.
func checkInvoke(ctx context.Context, method envelope.Method, operation string, body any) (*envelope.Outcome, error) {
	raw, ok := body.([]byte)
	if !ok {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	return method.Handle(ctx, envelope.Request{
		RequestID:   "pin",
		OperationID: operation,
		Body:        raw,
	})
}

// P6a pins: the host observation and the slot's socket observation reject a
// malformed request before the admission. Under it, no slot, a closing or
// uncertain slot, another binding, and for the socket another slot, are the
// store-unavailable refusal outcome before any approval refresh or native
// effect.
func TestVerificationObservationRefusesWithTheStoreUnavailableCode(t *testing.T) {
	const refused = "refused COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
	methods := func(f *checkNativeFixture) map[string]envelope.Method {
		return map[string]envelope.Method{
			"host":   f.s.Methods()["computer.connector.verification"],
			"socket": f.endpoint.methods["computer.connector.verification"],
		}
	}
	t.Run("before the admission", func(t *testing.T) {
		f := newCheckNativeFixture(t)
		query := wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding}
		for name, method := range methods(f) {
			for _, row := range []struct {
				operation string
				body      any
			}{{"operation", query}, {"", []byte(`{"binding":`)}, {"", []byte(`{}`)}} {
				var out *envelope.Outcome
				err := f.unadmitted(func(ctx context.Context) error {
					var err error
					out, err = checkInvoke(ctx, method, row.operation, row.body)
					return err
				})
				if got := outcomeClass(out, err); got != "refused invalid_ingress_request" {
					t.Fatal(name, row.operation, got)
				}
			}
		}
	})
	for _, row := range []struct {
		name    string
		prepare func(f *checkNativeFixture, query *wire.ComputerConnectorVerificationQuery) func()
	}{
		{"no slot", func(f *checkNativeFixture, _ *wire.ComputerConnectorVerificationQuery) func() { f.close(); return nil }},
		{"closing", func(f *checkNativeFixture, _ *wire.ComputerConnectorVerificationQuery) func() {
			f.closeFails()
			return nil
		}},
		{"startup uncertain", func(f *checkNativeFixture, query *wire.ComputerConnectorVerificationQuery) func() {
			f.uncertain()
			query.Binding = f.opened.Endpoint.Binding
			return nil
		}},
		{"other binding", func(_ *checkNativeFixture, query *wire.ComputerConnectorVerificationQuery) func() {
			query.Binding.BackendGeneration = "other"
			return nil
		}},
	} {
		for _, name := range []string{"host", "socket"} {
			t.Run(row.name+" "+name, func(t *testing.T) {
				f := newCheckNativeFixture(t)
				query := wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding}
				refreshes := 0
				f.journal.after = func() { refreshes++ }
				restore := row.prepare(f, &query)
				method := methods(f)[name]
				refreshes = 0
				out, err := checkInvoke(context.Background(), method, "", query)
				if restore != nil {
					restore()
				}
				if got := outcomeClass(out, err); got != refused || refreshes != 0 || f.native.Calls != 0 {
					t.Fatal(got, refreshes, f.native.Calls)
				}
			})
		}
	}
}
