package port

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/journal"
)

// StoreMode is the closed choice of the trusted launcher between first
// provisioning and an existing store. Open never falls back to create.
type StoreMode string

const (
	StoreCreate StoreMode = "create"
	StoreOpen   StoreMode = "open"
)

// JournalOpening opens one backend's lifecycle journal and keeps the writer.
// Create claims a never-used journal; Succeed replaces exactly the retirement
// the proof names with an empty journal of the next scope. Neither retries nor
// falls back to the other.
type JournalOpening interface {
	Create(context.Context) error
	Succeed(context.Context, journal.Scope, CleanRetirement) error
}
