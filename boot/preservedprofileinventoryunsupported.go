//go:build !darwin

package boot

import (
	"context"
	"github.com/legrch/farol/modules/chat/app/services/handoff"
	recoverynative "github.com/legrch/farol/modules/chat/infra/native/recovery"
)

type preservedProfileInventory struct{}

func capturePreservedProfileInventory(context.Context, preservedProfileInspectionInput, NativeRoot) (*preservedProfileInventory, error) {
	return nil, handoff.Refused
}
func verifyPreservedProfileInventory(context.Context, *preservedProfileInventory, *recoverynative.Preservation) error {
	return handoff.Refused
}
