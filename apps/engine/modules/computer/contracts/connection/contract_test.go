package connection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// answering is a labelled double of the owner of the connection checks.
type answering struct {
	result *app.CurrentResult
	err    error
}

func (a answering) Current(context.Context, app.CurrentQuery) (*app.CurrentResult, error) {
	return a.result, a.err
}

func TestTheConnectionIsMappedWhole(t *testing.T) {
	c := New(answering{result: &app.CurrentResult{App: "app", RuntimeGeneration: "live", ConnectorGeneration: 2, ComputerGeneration: 3}})
	got, err := c.Current(context.Background(), CurrentRequest{})
	if err != nil || *got != (CurrentResponse{App: "app", RuntimeGeneration: "live", ConnectorGeneration: 2, ComputerGeneration: 3}) {
		t.Fatal(got, err)
	}
}

func TestEveryFailureIsARefusalWithItsCode(t *testing.T) {
	other := errors.New("anything")
	for err, code := range map[error]string{
		domain.CheckUnresolved:    "CONNECTION_CHECK_SETUP_UNRESOLVED",
		domain.CheckNotSetUp:      "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP",
		domain.CheckNotRunning:    "CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
		domain.CheckAppRequired:   "CONNECTOR_APP_TARGET_REQUIRED",
		domain.CheckUnreadable:    "CONNECTION_CHECK_HOST_NOT_READY",
		domain.CheckOwnerChanged:  "CONNECTION_CHECK_OWNER_CHANGED",
		domain.CheckChallengeUsed: "CONNECTION_CHECK_ALREADY_ATTEMPTED",
		other:                     "CONNECTION_CHECK_HOST_NOT_READY",
	} {
		got, refused := New(answering{err: err}).Current(context.Background(), CurrentRequest{})
		var own *failure.Error
		if got != nil || !errors.As(refused, &own) || own.Kind() != failure.Refused || own.Code() != code || !errors.Is(refused, err) {
			t.Error(err, got, refused)
		}
	}
	var none *app.ConnectionCheckOwner
	if got, err := New(none).Current(context.Background(), CurrentRequest{}); got != nil || !errors.Is(err, domain.CheckUnreadable) {
		t.Error(got, err)
	}
}
