//go:build !darwin && !linux

package mutation

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
)

func (*Repo) freshHistory(context.Context, SettledSelection) (bool, error) {
	return false, errors.Join(errProcessSafetyUnconfirmed, fault.Unavailable())
}
