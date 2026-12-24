package peer

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// SelectedPublication is what the current publication names for one selected
// read. Authority is the grant compared whole, so its dynamic type must be
// comparable.
type SelectedPublication struct {
	Authority any
	Binding   task.Binding
	Reference task.Reference
}

// SelectedOwner reads the publication under its owner's current-publication
// gate. It only copies values.
type SelectedOwner func(context.Context) (SelectedPublication, error)

// SelectedLease narrows one read. Current fails once the lease no longer holds.
type SelectedLease struct {
	Deadline time.Time
	Current  func(context.Context) error
}

// SelectedAdmission admits one read under the lease of its socket.
type SelectedAdmission func(context.Context) (SelectedLease, error)
