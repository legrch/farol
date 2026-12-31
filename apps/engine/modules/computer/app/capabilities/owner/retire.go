package owner

import "context"

// Retire freezes this owner for retirement; a runtime without one has nothing
// to retire.
func (o *Capability) Retire() error {
	if o == nil {
		return nil
	}
	return o.Capability.Retire(context.Background())
}
