//go:build !darwin && !linux

package evidence

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Repo writes nothing on a platform whose folder identity cannot be held.
type Repo struct{}

var _ repo.Evidence = Repo{}

// Replace refuses before any effect.
func (Repo) Replace(context.Context, repo.ReplaceParams, func() bool) (string, error) {
	return "", failure.New(failure.Refused, "SUPPORT_EXPORT_FAILED")
}
