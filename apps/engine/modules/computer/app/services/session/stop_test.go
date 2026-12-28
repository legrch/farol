package session

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// stopSessions records each query and answers with err.
type stopSessions struct {
	err    error
	got    []any
	stop   *CurrentStopBindingResult
	verify *VerifyOriginalCloseResult
}

func (s *stopSessions) CurrentStopBinding(_ context.Context, q CurrentStopBindingQuery) (*CurrentStopBindingResult, error) {
	s.got = append(s.got, q)
	if s.err != nil {
		return nil, s.err
	}
	return s.stop, nil
}

func (s *stopSessions) VerifyOriginalClose(_ context.Context, q VerifyOriginalCloseQuery) (*VerifyOriginalCloseResult, error) {
	s.got = append(s.got, q)
	if s.err != nil {
		return nil, s.err
	}
	return s.verify, nil
}

// slotBinding names one slot in the tests of the session's evidence.
var slotBinding = connector.Binding{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "9007199254740993"}

// The stop binding drops the profile and keeps every other identity field; the
// acknowledgement query keeps its argument order. Each passes the session's
// refusal througstops.
func TestStopsMapTheOriginalConnectorEvidence(t *testing.T) {
	sessions := &stopSessions{stop: &CurrentStopBindingResult{Binding: slotBinding}, verify: &VerifyOriginalCloseResult{}}
	stops := Stops{Sessions: sessions}
	got, err := stops.CurrentStopBinding(context.Background())
	want := capability.StopConnectorBinding{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: slotBinding.ConnectorGeneration}
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	if err := stops.VerifyOriginalClose(context.Background(), "parent", "operation", "digest", "backend", "runtime"); err != nil {
		t.Fatal(err)
	}
	if query := sessions.got[1]; !reflect.DeepEqual(query, VerifyOriginalCloseQuery{ParentID: "parent", OperationID: "operation",
		ReceiptDigest: "digest", BackendGeneration: "backend", RuntimeID: "runtime"}) {
		t.Fatal(query)
	}
	sessions.err = errors.New("refused")
	if got, err := stops.CurrentStopBinding(context.Background()); !errors.Is(err, sessions.err) || got != (capability.StopConnectorBinding{}) {
		t.Fatal(got, err)
	}
	if err := stops.VerifyOriginalClose(context.Background(), "parent", "operation", "digest", "backend", "runtime"); !errors.Is(err, sessions.err) {
		t.Fatal(err)
	}
}
