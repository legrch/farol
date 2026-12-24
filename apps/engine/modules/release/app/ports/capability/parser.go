package capability

import (
	"context"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// HelperRequestParser reuses the existing helper-input application owner through
// a consumer-owned port. Parse has no effects, returns independent values and
// exposes only its closed input/acceptance/canceled/unavailable error codes,
// each as an updater ClassifiedRefusal returned directly: consumers read the typed code.
// Trusted composition supplies a non-panicking, non-typed-nil implementation.
type HelperRequestParser interface {
	Parse(context.Context, []byte) (release.HelperRequest, error)
}
