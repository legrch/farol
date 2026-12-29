package selftest

import "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"

// WriteChild is the identity of b's fixture write, the child whose read
// lease discloses b.
func WriteChild(b mutation.SelfTestBinding) mutation.Identity {
	suffix := "-st1-write"
	if b.Version == 4 {
		suffix = "-st4-write"
	} else if b.Version == 3 {
		suffix = "-st3-write"
	} else if b.Version == 2 {
		suffix = "-st2-write"
	}
	return mutation.Identity{Scope: mutation.ScopeConnector, OperationID: b.Identity.OperationID + suffix, OwnerID: b.Identity.OwnerID, ProfileID: b.Identity.ProfileID, ComputerID: b.Identity.ComputerID}
}

// CheckPath is the fixture file of b's scratch.
func CheckPath(b mutation.SelfTestBinding) string {
	return mutation.ScratchPath(b.Identity.OperationID) + "/check.txt"
}
