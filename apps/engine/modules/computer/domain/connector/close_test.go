package connector

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

func TestAcknowledgesAnswersLikeTheDesktop(t *testing.T) {
	type stored struct {
		BuildID             string `json:"buildId"`
		ProfileID           string `json:"profileId"`
		BackendGeneration   string `json:"backendGeneration"`
		RuntimeID           string `json:"runtimeId"`
		ConnectorGeneration string `json:"connectorGeneration"`
	}
	answers(t, "acknowledge", func(t *testing.T, input struct {
		Closed       bool   `json:"closed"`
		Acknowledged stored `json:"acknowledged"`
		Original     stored `json:"original"`
	}) any {
		return map[string]any{"acknowledged": Acknowledges(input.Closed, wire.Binding(input.Acknowledged), wire.Binding(input.Original))}
	})
}

func TestRecoveryRefusalAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "recovery", func(t *testing.T, input struct {
		Recovery string `json:"recovery"`
	}) any {
		return refused(t, RecoveryRefusal(input.Recovery))
	})
}
