package computerroot_test

import (
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	selftestdesktop "github.com/legrch/farol/modules/computer/desktop/selftest"
)

// selfTest is the self-test over one slot of this connector.
func (s *computerConnector) selfTest(slot *connectordesktop.Slot) selftestdesktop.Connector {
	return s.root.selfTest(s.Connector).Over(slot)
}
