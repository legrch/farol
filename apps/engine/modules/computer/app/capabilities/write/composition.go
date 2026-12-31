package write

import "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"

// Composition: the shared mutation owner preserves approved write access.
// Shell requires an independently selected producer for the supported native
// build. A ledger of another root refuses every Open.
func (c *Capability) Composition() client.ConnectorComposition {
	w := c.writer()
	shell, reason := c.d.Shell()
	if shell != nil {
		reason = ""
	}
	return client.ConnectorComposition{Write: w.Editing(), Shell: shell != nil && w.Editing(), ShellRefusal: reason,
		Foreign: w.Editing() && !w.Joined}
}
