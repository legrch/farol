// Package port keeps only the three port types that the content-pinned files of
// infra/clients/process name. Moving them changes those files, which needs a new native
// qualification; every other Computer port lives under app/ports.
package port

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// AccessSnapshot is a coherent participant/approval view, never two separately
// awaited snapshots. Missing participant and approval remain distinct facts.
type AccessSnapshot struct {
	Participant *authority.Participant
	Approval    *authority.Approval
}

type Clock interface{ Now() time.Time }

type Root struct{ Path, Device, Inode string }
