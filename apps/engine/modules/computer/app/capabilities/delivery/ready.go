package delivery

import (
	"context"
	"errors"
)

var absent = errors.New("settings_delivery_unavailable")

// Ready reports a composed delivery. The nil one of a launch without a mutation
// owner is not.
func (d *Capability) Ready(context.Context) error {
	if d == nil || d.dependencies.Publication == nil {
		return absent
	}
	return nil
}
