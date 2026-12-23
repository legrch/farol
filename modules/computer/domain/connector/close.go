package connector

// Acknowledges reports that a Close result closed exactly the original binding.
// Anything else is no evidence that the connector stopped.
func Acknowledges(closed bool, acknowledged, original Binding) bool {
	return closed && acknowledged == original
}

// RecoveryRefusal says why a Close that did not settle recovery refuses the
// next step. Recovery is the receipt's own word; only "settled" refuses
// nothing, and an unknown operation stays an unknown outcome.
func RecoveryRefusal(recovery string) error {
	switch recovery {
	case "settled":
		return nil
	case "pending_operation":
		return RefusedRecoveryPending
	case "operation_unknown":
		return RefusedUnknown
	case "authority_unknown":
		return RefusedRecoveryAuthority
	}
	return RefusedRecovery
}
