//go:build !darwin && !linux

package evidence

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Repo writes nothing on a platform whose folder identity cannot be held.
type Repo struct{}

var _ repoport.Evidence = Repo{}

// Replace refuses before any effect.
func (Repo) Replace(context.Context, repoport.ReplaceParams, func() bool) (string, error) {
	return "", failure.New(failure.Refused, "SUPPORT_EXPORT_FAILED")
}
