package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// UpdaterReadiness is the opaque pre-acknowledgement readiness of one
// Milestone; only that Milestone reads it.
type UpdaterReadiness interface{}

// UpdaterResult is an observed terminal policy value of one execution.
type UpdaterResult struct{ Phase, Code string }

// UpdaterMilestone is the execution owner of one immutable request.
type UpdaterMilestone interface {
	Inspect(context.Context, client.HelperInstallationObservation) (UpdaterReadiness, error)
	Execute(context.Context, client.UpdaterRuntime, UpdaterReadiness) (*UpdaterResult, error)
}

// UpdaterMilestones constructs a Milestone; recovery is the policy owner of a
// recover request only.
type UpdaterMilestones interface {
	New(context.Context, release.HelperRequest, ...HelperRecoveryPolicies) (UpdaterMilestone, error)
}
