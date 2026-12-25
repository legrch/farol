package connector

import "testing"

func TestSelectClientAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "selectClient", func(settings Settings, input ClientSelection) (Delta, error) {
		return SelectClient(settings, input, recordNow)
	})
}

func TestSelectTunnelAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "selectTunnel", func(settings Settings, input struct {
		TunnelID string `json:"tunnelId"`
	}) (Delta, error) {
		return SelectTunnel(settings, input.TunnelID)
	})
}
