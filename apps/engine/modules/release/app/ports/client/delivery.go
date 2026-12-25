package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

// DeliveryProcesses reads the process table.
type DeliveryProcesses interface {
	// Self is this process.
	Self(context.Context) (delivery.Producer, error)
	// Ended is whether there certainly is no process of that id.
	Ended(ctx context.Context, pid int64) bool
}

// DeliveryImage holds the image whose tools judge the next package.
type DeliveryImage interface{ Select(delivery.Image) }
