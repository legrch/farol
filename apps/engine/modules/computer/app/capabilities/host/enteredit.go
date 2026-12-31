package host

import "github.com/legrch/farol/apps/engine/modules/computer/domain/host"

// EnterEdit enters one edit under its operation, which the desktop may have
// entered too: one operation is one entry. False where nothing is admitted or a
// drain holds edits off; then nothing was entered.
func (c *Capability) EnterEdit(operation string) (leave func(), entered bool) {
	if c.Enter(operation, host.Edit) != host.Recorded {
		return nil, false
	}
	return func() { c.Leave(operation) }, true
}
