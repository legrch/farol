package disk

import (
	"errors"
	"os"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

// closeFile closes one file of the store. A lost receipt stays with the disk,
// which serves nothing after it.
func (d *Disk) closeFile(file *os.File) error {
	err := d.operations.CloseFile(file)
	if err == nil {
		return nil
	}
	failure := fault.Refuse(err)
	d.cleanupErr = errors.Join(d.cleanupErr, failure)
	return failure
}
