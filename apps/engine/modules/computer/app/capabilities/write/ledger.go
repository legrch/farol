package write

import repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"

// Ledger is the composed mutation ledger of this root.
func (c *Capability) Ledger() repoport.ConnectorLedger {
	w := c.writer()
	if !w.Serves() {
		return nil
	}
	return w.Records
}
