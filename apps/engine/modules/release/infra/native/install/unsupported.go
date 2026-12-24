//go:build !darwin

package install

import (
	"context"

	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
)

func resolveExecutable(context.Context, int) (string, error) {
	return "", installdomain.New(installdomain.PlatformUnsupported)
}
