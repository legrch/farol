package document

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Hold stops serving without the protected store: none is shown served, and the
// root's fence is withdrawn in memory alone.
func (d *Capability) Hold(context.Context) error {
	d.serve(settings.Served{Kind: settings.ServedNone})
	_, err := d.dependencies.Root.Withdraw()
	return err
}
