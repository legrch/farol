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

func inspectEmptyExisting(context.Context, Root) (*EmptyInspection, error) {
	return nil, unavailable()
}

func withClosedEmptyInspection(context.Context, Root, func(EmptyInspection) error) error {
	return unavailable()
}

func inspectOwnerExisting(context.Context, Root, []ExpectedOwnerRecord, func(OwnerInspection) error) (*OwnerInspection, error) {
	return nil, unavailable()
}

func InspectPreservedAfterMachineRestart(context.Context, Root, SettledSelection, []ExpectedPreservedRecord, string, func(PreservedInspection) error) (*PreservedInspection, error) {
	return nil, unavailable()
}

func inspectPreservedExisting(context.Context, Root, []ExpectedPreservedRecord, func(PreservedInspection) error) (*PreservedInspection, error) {
	return nil, unavailable()
}

func inspectSettledExisting(context.Context, Root, [settledRecordCount]ExpectedSettledRecord, func(SettledInspection) error) (*SettledInspection, error) {
	return nil, unavailable()
}

func inspectInterruptedChatSettledExisting(context.Context, Root, [interruptedChatSettledRecordCount]ExpectedSettledRecord, func(InterruptedChatSettledInspection) error) (*InterruptedChatSettledInspection, error) {
	return nil, unavailable()
}

// Retired are the records under the launch root's mutations that an earlier
// release wrote; here they cannot be read.
type Retired struct{ Root string }

func (Retired) Settled(context.Context) (bool, error) { return false, unavailable() }
