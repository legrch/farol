package connection

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestCallCannotConfirmAnotherIdentity(t *testing.T) {
	tunnel, other := "one", "two"
	c := connector.Connector{
		TunnelID:   &tunnel,
		Generation: 7,
	}
	if Capture(c, "07") != nil || Capture(connector.Connector{}, "0") != nil {
		t.Fatal("captured a different generation or missing tunnel")
	}
	first := Capture(c, "7")
	c.ChatGPTApp = &connector.AppSelection{
		TunnelID:            tunnel,
		ConnectorGeneration: 7,
		Name:                "Farol",
	}
	chosen := Capture(c, "7")
	if first == nil || chosen == nil {
		t.Fatal("missing call")
	}
	refused := func(call *Call, current connector.Connector) {
		t.Helper()
		delta, err := call.Confirm(connector.Settings{Connector: current}, "later")
		if !errors.Is(err, domain.ErrConnectorAppChanged) || !delta.Unchanged() {
			t.Fatal("late call changed the record", delta, err)
		}
	}
	refused(first, c)
	c.ChatGPTApp.Name = "Other"
	refused(chosen, c)
	c.ChatGPTApp = nil
	refused(chosen, c)
	c.TunnelID = &other
	refused(first, c)
	c.TunnelID = nil
	refused(first, c)
	c.TunnelID = &tunnel
	c.Generation++
	refused(first, c)
}

func TestTwoCallsKeepTheFirstSavedTime(t *testing.T) {
	tunnel := "one"
	s := connector.Settings{Connector: connector.Connector{
		TunnelID:   &tunnel,
		Generation: 7,
	}}
	first, late := Capture(s.Connector, "7"), Capture(s.Connector, "7")
	delta, err := first.Confirm(s, "first")
	if err != nil || delta.Connector == nil || delta.Connector.Confirmation == nil {
		t.Fatal(delta, err)
	}
	s.Connector.Confirmation = delta.Connector.Confirmation.Value
	s.Revision = *delta.Revision
	again, err := late.Confirm(s, "late")
	if err != nil || !again.Unchanged() || s.Connector.Confirmation.ConfirmedAt != "first" || Capture(s.Connector, "7") != nil {
		t.Fatal(again, err)
	}
}
