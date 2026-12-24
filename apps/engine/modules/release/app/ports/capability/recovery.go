package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// HelperRecoveryPolicies is consumed by installation composition. Boot adapts
// the ORIGINAL recovery application owner, keeping service-to-service imports
// out of pure application packages. Neither factory supplies native admission.
type HelperRecoveryPolicies interface {
	Observe(context.Context, release.HelperRequest, client.HelperRecoveryObservation) (HelperRecoveryInspection, error)
	Bind(context.Context, release.HelperRequest, client.HelperRecoveryRuntime) (HelperRecoveryReconciliation, error)
}

type HelperRecoveryInspection interface{ Inspect(context.Context) error }

type HelperRecoveryReconciliation interface {
	Reconcile(context.Context) (string, error)
}
