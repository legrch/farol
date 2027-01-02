package connector

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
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
		return map[string]any{"acknowledged": Acknowledges(input.Closed, identity.Binding(input.Acknowledged), identity.Binding(input.Original))}
	})
}

func TestRecoveryRefusalAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "recovery", func(t *testing.T, input struct {
		Recovery string `json:"recovery"`
	}) any {
		return refused(t, RecoveryRefusal(input.Recovery))
	})
}

func TestARecoveryIsTheSameOnlyInEveryPart(t *testing.T) {
	first, second := "tunnel_first", "tunnel_second"
	held := KeyRecovery{
		Generation: 2,
		Revision:   7,
		TunnelID:   &first,
	}
	copied := first
	for name, row := range map[string]struct {
		one   *KeyRecovery
		other *KeyRecovery
		same  bool
	}{
		"neither":        {nil, nil, true},
		"one only":       {&held, nil, false},
		"the other only": {nil, &held, false},
		"equal tunnels": {&held, &KeyRecovery{
			Generation: 2,
			Revision:   7,
			TunnelID:   &copied,
		}, true},
		"no tunnel": {&KeyRecovery{
			Generation: 2,
			Revision:   7,
		}, &KeyRecovery{
			Generation: 2,
			Revision:   7,
		}, true},
		"generation": {&held, &KeyRecovery{
			Generation: 3,
			Revision:   7,
			TunnelID:   &first,
		}, false},
		"revision": {&held, &KeyRecovery{
			Generation: 2,
			Revision:   8,
			TunnelID:   &first,
		}, false},
		"another tunnel": {&held, &KeyRecovery{
			Generation: 2,
			Revision:   7,
			TunnelID:   &second,
		}, false},
		"a missing tunnel": {&held, &KeyRecovery{
			Generation: 2,
			Revision:   7,
		}, false},
	} {
		if row.one.Same(row.other) != row.same {
			t.Error(name)
		}
	}
}
