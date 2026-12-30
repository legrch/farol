package folder

import "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"

// Admissions samples the desktop before the connector reservation.
func Admissions(facts func() capability.ResumeFacts, busy func() bool) func() Facts {
	return func() Facts {
		held := facts()
		return Facts{Closed: held.Closed, Connecting: busy()}
	}
}
