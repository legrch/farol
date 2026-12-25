package container

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
)

type accountSendClock struct{ now uint64 }

func (c *accountSendClock) NowMillis() uint64 { return c.now }

func accountSendSnapshot() bridge.AccountObservation {
	return bridge.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: 1, ExpiresAtMillis: 100}
}
