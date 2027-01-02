package connection

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func runningConnection() Connection {
	tunnel := "one"
	return Connection{
		Saved: connector.Settings{
			Computer: connector.Computer{Generation: 3},
			Connector: connector.Connector{
				TunnelID:     &tunnel,
				Generation:   7,
				TunnelClient: &connector.TunnelClient{},
				Credential:   connector.CredentialStored,
				Runtime: &connector.Runtime{
					ConnectorGeneration: 7,
					RuntimeObservation: connector.RuntimeObservation{
						State:              connector.RuntimeReady,
						BuildID:            "build",
						ComputerGeneration: 3,
						RuntimeGeneration:  "run",
					},
				},
			},
		},
		Process: connector.Process{
			Running: true,
			Runtime: "run",
			Session: connector.Session{Open: true},
		},
	}
}

func TestRunningIsIndependentOfSavedContact(t *testing.T) {
	c := runningConnection()
	if c.PlanStart("build", false) != CheckRunning || !c.CanSample("build", nil) || c.PlanStart("build", true) != Repair {
		t.Fatal("the current runtime was not recognised")
	}
	c.Saved.Connector.Confirmation = &connector.Confirmation{
		TunnelID:            "one",
		ConnectorGeneration: 7,
		ConfirmedAt:         "first",
	}
	c.Process.Running = false
	if !c.Saved.Connector.Confirmed() || c.Running("build") || c.PlanStart("build", false) != Repair {
		t.Fatal("saved contact kept a stopped process running")
	}
	c.Process.Unresolved = true
	if c.PlanStart("build", false) != Unresolved {
		t.Fatal("replaced a process of unknown outcome")
	}
	c.Process.Unresolved = false
	c.Saved.Connector.Runtime.State = connector.RuntimeUnknown
	if c.PlanStart("build", true) != Unresolved {
		t.Fatal("replaced an unresolved saved runtime")
	}
	c.Saved.Connector.Runtime = nil
	if c.PlanStart("build", false) != StartNew {
		t.Fatal("tried to repair an absent runtime")
	}
}

func TestObservationBelongsToTheSessionThatWasSampled(t *testing.T) {
	c := runningConnection()
	if c.CanSample("other", nil) || c.CanSample("build", &Evidence{RuntimeGeneration: "old"}) {
		t.Fatal("admitted a different runtime")
	}
	poll := &Polling{Binding: c.Process.Session.Binding}
	if !c.Accepts(c.Process, poll) || c.Accepts(c.Process, nil) {
		t.Fatal("wrong judgement of current polling")
	}
	ended := c
	ended.Process.Ended = true
	if c.Accepts(ended.Process, poll) || ended.Accepts(ended.Process, poll) {
		t.Fatal("accepted the observation of a client that ended")
	}
	next := c.Process
	next.Session.Binding.RuntimeID = "next"
	if c.Accepts(next, poll) {
		t.Fatal("accepted a late observation after replacement")
	}
	poll.Binding = next.Session.Binding
	if c.Accepts(c.Process, poll) {
		t.Fatal("accepted another session's observation")
	}
	c.Process.Session.Open = false
	if c.CanSample("build", nil) {
		t.Fatal("admitted a closed session")
	}
}

func TestAConnectorIsLiveWhileItRunsIsOpenOrIsRecovered(t *testing.T) {
	for name, row := range map[string]struct {
		process connector.Process
		want    bool
	}{
		"none":     {connector.Process{Starting: true}, false},
		"running":  {connector.Process{Running: true}, true},
		"open":     {connector.Process{Session: connector.Session{Open: true}}, true},
		"recovery": {connector.Process{Recovering: true}, true},
	} {
		if got := Live(row.process); got != row.want {
			t.Error(name, got)
		}
	}
}

func TestOnlyAnUnknownRuntimeWithoutAnOpenEffectHasAnEndedClient(t *testing.T) {
	unknown := document.New().With("connectors.secureMcp.runtime",
		document.New(document.Pair{
			Key:   "state",
			Value: "outcome_unknown",
		}))
	for name, row := range map[string]struct {
		document *document.Object
		process  connector.Process
		want     bool
	}{
		"nothing saved": {nil, connector.Process{}, false},
		"no runtime":    {document.New(), connector.Process{}, false},
		"unknown":       {unknown, connector.Process{}, true},
		"unresolved":    {unknown, connector.Process{Unresolved: true}, false},
	} {
		if got := ClientEnded(row.document, row.process); got != row.want {
			t.Error(name, got)
		}
	}
}
