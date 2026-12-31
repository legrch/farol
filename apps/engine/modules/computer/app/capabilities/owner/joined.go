package owner

import mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"

// Joined reports that this owner serves exactly root.
func (o *Capability) Joined(root mutationcap.RootID) bool {
	return o.own().Serves(root)
}
