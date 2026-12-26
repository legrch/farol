package client

import (
	"context"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

// DeliveryProcesses reads the process table.
type DeliveryProcesses interface {
	// Self is this process.
	Self(context.Context) (delivery.Producer, error)
	// Ended is whether the process of that id that wrote a record at that time, in
	// milliseconds, certainly is no more.
	Ended(ctx context.Context, pid, written int64) bool
	// Gone is whether certainly no process has that id.
	Gone(ctx context.Context, pid int64) bool
	// Booted is when the Mac last started, in milliseconds.
	Booted() (int64, bool)
}

// DeliverySlot measures the installed application.
type DeliverySlot interface {
	// Holds is whether the application at that path is that build, by its whole
	// content. An error says that it could not be told.
	Holds(ctx context.Context, slot string, build release.Build) (bool, error)
}

// DeliveryImage holds the image whose tools judge the next package.
type DeliveryImage interface{ Select(delivery.Image) }
