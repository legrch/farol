//go:build !darwin && !linux

package mutation

import (
	"context"
	"errors"
)

func openNative(context.Context, Root) (storage, error) {
	return nil, failure("WORKSPACE_MUTATION_STORE_UNSUPPORTED")
}

func (*Repository) freshHistory(context.Context, SettledSelection) (bool, error) {
	return false, errors.Join(errProcessSafetyUnconfirmed, unavailable())
}

func (*Repository) InspectFreshProcesses(context.Context, SettledSelection) (bool, error) {
	return false, unavailable()
}

func (*Repository) InspectStagingProcesses(context.Context, SettledSelection) (bool, error) {
	return false, unavailable()
}
