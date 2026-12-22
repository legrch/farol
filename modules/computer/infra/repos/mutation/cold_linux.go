package mutation

import (
	"context"

	"github.com/legrch/farol/modules/computer/infra/boot"
)

// Linux is a test target; its boot_id gives what Darwin's session UUID gives.
func readBootSession() (string, error) { return boot.New().Current(context.Background()) }
