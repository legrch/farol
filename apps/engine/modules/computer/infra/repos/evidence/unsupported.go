//go:build !darwin && !linux

package evidence

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// File writes nothing on a platform whose folder identity cannot be held.
type File struct{}

var _ repo.Evidence = File{}

// Replace refuses before any effect.
func (File) Replace(context.Context, string, []byte, func() bool) (string, error) {
	return "", failure.New(failure.Refused, "SUPPORT_EXPORT_FAILED")
}
