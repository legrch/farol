package owner

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func (o *Capability) SettingsEngine() capabilityport.SettingsEngine {
	return o.engine()
}
