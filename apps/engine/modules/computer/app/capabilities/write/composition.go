package write

import clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"

// Composition: the shared mutation owner preserves approved write access.
// Shell requires an independently selected producer for the supported native
// build. A ledger of another root refuses every Open.
func (c *Capability) Composition() clientport.ConnectorComposition {
	w := c.writer()
	selected := c.d.Shell.Shell()
	shell, reason := selected.Selection, selected.Reason
	if shell != nil {
		reason = ""
	}
	return clientport.ConnectorComposition{
		Write:        w.Editing(),
		Shell:        shell != nil && w.Editing(),
		ShellRefusal: reason,
		Foreign:      w.Editing() && !w.Joined,
	}
}
