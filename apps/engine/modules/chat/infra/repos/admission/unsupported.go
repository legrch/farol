//go:build !darwin && !linux

package admission

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// Other systems have no record directory, so no turn is ever admitted there.
type system struct{}

func native() system { return system{} }

// Admit creates nothing on this system.
func (*Repository) Admit(context.Context, string, string) repo.TurnAdmission {
	return repo.TurnUnavailable
}

// Release removes nothing on this system.
func (*Repository) Release(context.Context, string) repo.TurnRelease {
	return repo.ReleaseUnavailable
}
