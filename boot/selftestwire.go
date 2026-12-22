package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/services/session"
	selftestdesktop "github.com/legrch/farol/modules/computer/desktop/selftest"
	"github.com/legrch/farol/transport/desktop"
)

// selfTestMethods wires the self-test desktop adapter to the session's
// current slot and this root's self-test owners.
func (s *computerConnector) selfTestMethods() map[string]desktop.Method {
	return selftestdesktop.SelfTest{Slot: func(ctx context.Context) (*selftestdesktop.Slot, error) {
		out, err := s.session.SelfTestSlot(ctx, session.SelfTestSlotQuery{})
		if err != nil {
			return nil, err
		}
		// The session service only ever hands out its own slots.
		return s.selfTest(out.Slot.(*connectorSlot)).Operations(), nil
	}}.Methods()
}
