package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

// DeliveryProcesses reads the process table.
type DeliveryProcesses interface {
	// Self is this process.
	Self(context.Context) (delivery.Producer, error)
	// Ended is whether the process of that id that wrote a record at that time, in
	// milliseconds, certainly is no more.
	Ended(ctx context.Context, pid, written int64) bool
}

// DeliveryImage holds the image whose tools judge the next package.
type DeliveryImage interface{ Select(delivery.Image) }
