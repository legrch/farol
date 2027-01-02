package delivery

import (
	"context"
	"errors"
)

var absent = errors.New("settings_delivery_unavailable")

// Ready reports a composed delivery.
func (d *Capability) Ready(context.Context) error {
	if d.dependencies.Store == nil {
		return absent
	}
	return nil
}
