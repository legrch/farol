package execution

import clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"

// Native is the file client owned by this route.
func (c *Capability) Native() clientport.Workspace { return c.native }
