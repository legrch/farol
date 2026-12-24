//go:build darwin || linux

package computerroot_test

import (
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
)

// selection is the owner selection of one original operation, for a test that
// reads the journal beside the composed owner.
func (s *SettingsMutationIngress) selection(operation string, generation uint64) mutationsvc.OwnerSelection {
	return mutationsvc.OwnerSelection{OperationID: operation, OwnerID: s.computer.ownerID, ProfileID: s.computer.peer.ProfileId, ComputerID: s.computer.computerID, ComputerGeneration: generation}
}
