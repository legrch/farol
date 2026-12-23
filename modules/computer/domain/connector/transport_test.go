package connector

import "testing"

func TestTransportVerdictAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "transport", func(t *testing.T, input struct {
		Terminal          *TunnelObservation `json:"terminal"`
		RuntimeGeneration string             `json:"runtimeGeneration"`
		Healthy           bool               `json:"healthy"`
	}) any {
		return map[string]any{"verdict": TransportVerdict(input.Terminal, input.RuntimeGeneration, input.Healthy)}
	})
}
