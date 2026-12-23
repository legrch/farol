package connector

import "testing"

func TestAcknowledgesAnswersLikeTheDesktop(t *testing.T) {
	type wire struct {
		BuildID             string `json:"buildId"`
		ProfileID           string `json:"profileId"`
		BackendGeneration   string `json:"backendGeneration"`
		RuntimeID           string `json:"runtimeId"`
		ConnectorGeneration string `json:"connectorGeneration"`
	}
	answers(t, "acknowledge", func(t *testing.T, input struct {
		Closed       bool `json:"closed"`
		Acknowledged wire `json:"acknowledged"`
		Original     wire `json:"original"`
	}) any {
		return map[string]any{"acknowledged": Acknowledges(input.Closed, Binding(input.Acknowledged), Binding(input.Original))}
	})
}

func TestRecoveryRefusalAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "recovery", func(t *testing.T, input struct {
		Recovery string `json:"recovery"`
	}) any {
		return refused(t, RecoveryRefusal(input.Recovery))
	})
}
