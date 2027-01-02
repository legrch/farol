package publication

import sourcepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"

// Owners joins the current grants to the latest measured stop authority.
func (g Grants) Owners(measured func() *sourcepeer.Controls) Owners {
	return Owners{
		Grants:   g,
		Measured: Measured(measured),
	}
}
