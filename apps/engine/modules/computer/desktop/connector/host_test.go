package connector

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
)

// hostSessions records the last command or query of each host operation and
// answers with err.
type hostSessions struct {
	err    error
	got    []any
	open   *session.OpenResult
	stop   *session.CurrentStopBindingResult
	verify *session.VerifyOriginalCloseResult
	// onClose runs inside Close, before it answers.
	onClose func(session.CloseCommand) error
	// limit answers OpenLimit where a test has something to say of it.
	limit func(context.Context) (*session.OpenLimitResult, error)
}

func (s *hostSessions) Open(_ context.Context, cmd session.OpenCommand) (*session.OpenResult, error) {
	s.got = append(s.got, cmd)
	if s.err != nil {
		return nil, s.err
	}
	return s.open, nil
}

func (s *hostSessions) OpenLimit(ctx context.Context, _ session.OpenLimitQuery) (*session.OpenLimitResult, error) {
	if s.limit != nil {
		return s.limit(ctx)
	}
	return &session.OpenLimitResult{}, nil
}
func (s *hostSessions) Settle(_ context.Context, cmd session.SettleCommand) (*session.SettleResult, error) {
	s.got = append(s.got, cmd)
	if s.err != nil {
		return nil, s.err
	}
	return &session.SettleResult{}, nil
}
func (s *hostSessions) Close(_ context.Context, cmd session.CloseCommand) (*session.CloseResult, error) {
	s.got = append(s.got, cmd)
	if s.onClose != nil {
		if err := s.onClose(cmd); err != nil {
			return nil, err
		}
	}
	if s.err != nil {
		return nil, s.err
	}
	return &session.CloseResult{}, nil
}
func (s *hostSessions) CurrentStopBinding(_ context.Context, q session.CurrentStopBindingQuery) (*session.CurrentStopBindingResult, error) {
	s.got = append(s.got, q)
	if s.err != nil {
		return nil, s.err
	}
	return s.stop, nil
}
func (s *hostSessions) VerifyOriginalClose(_ context.Context, q session.VerifyOriginalCloseQuery) (*session.VerifyOriginalCloseResult, error) {
	s.got = append(s.got, q)
	if s.err != nil {
		return nil, s.err
	}
	return s.verify, nil
}

// hostHome is a fixed identity and ledger.
type hostHome struct{ ledger repo.ConnectorLedger }

func (hostHome) Identity() client.ConnectorIdentity {
	return client.ConnectorIdentity{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
}
func (hostHome) Composition() client.ConnectorComposition { return client.ConnectorComposition{} }
func (h hostHome) Ledger() repo.ConnectorLedger           { return h.ledger }

// The stop binding drops the profile and keeps every other identity field; the
// acknowledgement query keeps its argument order. Each passes the session's
// refusal through.
func TestHostMapsTheOriginalConnectorEvidence(t *testing.T) {
	sessions := &hostSessions{stop: &session.CurrentStopBindingResult{Binding: BindingFromWire(sessionBinding)}, verify: &session.VerifyOriginalCloseResult{}}
	h := Host{Sessions: sessions}
	got, err := h.CurrentStopBinding(context.Background())
	want := connectorsvc.StopConnectorBinding{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: sessionBinding.ConnectorGeneration}
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	if err := h.VerifyOriginalClose(context.Background(), "parent", "operation", "digest", "backend", "runtime"); err != nil {
		t.Fatal(err)
	}
	if query := sessions.got[1]; !reflect.DeepEqual(query, session.VerifyOriginalCloseQuery{ParentID: "parent", OperationID: "operation",
		ReceiptDigest: "digest", BackendGeneration: "backend", RuntimeID: "runtime"}) {
		t.Fatal(query)
	}
	sessions.err = errors.New("refused")
	if got, err := h.CurrentStopBinding(context.Background()); !errors.Is(err, sessions.err) || got != (connectorsvc.StopConnectorBinding{}) {
		t.Fatal(got, err)
	}
	if err := h.VerifyOriginalClose(context.Background(), "parent", "operation", "digest", "backend", "runtime"); !errors.Is(err, sessions.err) {
		t.Fatal(err)
	}
}
