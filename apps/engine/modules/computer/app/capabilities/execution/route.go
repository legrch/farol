package execution

import "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"

// Native is the file client owned by this route.
func (c *Capability) Native() client.Workspace { return c.native }
