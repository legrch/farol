package tunnel

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Place names the client's folder and the desktop whose facts say what the
// client is given. Composition calls it once, before anything is served.
func (c *Capability) Place(directory string, desktop capability.Admissions) {
	c.directory, c.desktop = directory, desktop
}
