package approval

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// Owners opens one Capability per conversation behind the account owner port,
// each with a lock of its own: no conversation waits for another's approval.
type Owners struct{}

func (o Owners) Open(params capabilityport.OpenParams) (capabilityport.AccountOwner, error) {
	s, err := New(params.Scope, gate.New(), params.Clock)
	if err != nil {
		return nil, err
	}
	return s, nil
}
