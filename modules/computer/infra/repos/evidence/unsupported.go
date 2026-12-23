//go:build !darwin && !linux

package evidence

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// File writes nothing on a platform whose folder identity cannot be held.
type File struct{}

var _ repo.Evidence = File{}

// Replace refuses before any effect.
func (File) Replace(context.Context, string, []byte, func() bool) (string, error) {
	return "", failure.New(failure.Refused, "SUPPORT_EXPORT_FAILED")
}
