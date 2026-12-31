package document

import "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"

// Served is the last acknowledged publication.
func (d *Capability) Served() settings.Served {
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	return d.served
}
