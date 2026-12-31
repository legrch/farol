package authority

import (
	"errors"
	"slices"
)

// RequiredCapability is the capability that an admission of kind needs, or what
// refuses it before a lease is derived. fullObservation is the kind of an
// observation that needs full commands on both sides and then Shell. An empty
// catalogue asks no capability.
func RequiredCapability(kind, fullObservation Capability, g Grant, a Approval, emptyCatalogue bool) (Capability, error) {
	required := kind
	if kind == fullObservation {
		if g.Commands != FullCommands || a.Commands != FullCommands {
			return "", Fail("AUTHORITY_COMMAND_DENIED", "task-grant")
		}
		required = Shell
	}
	if !emptyCatalogue && (!slices.Contains(g.Capabilities, required) || kind == NetworkUse) {
		return "", Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant")
	}
	return required, nil
}

// RouteRefusal is a route's refusal in the words of an operation on it. No
// unclassified error establishes an absent owner or replay.
func RouteRefusal(err error) error {
	var failure *Failure
	if !errors.As(err, &failure) || failure == nil {
		return err
	}
	if failure.Source == "approval-refresh" {
		return Fail(failure.Code, "authority-store")
	}
	// Connector lifetime withdrawal is an unavailable current authority.
	if failure.Code == "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" && failure.Source == "connector-owner" {
		return Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	return Fail(failure.Code, failure.Source)
}
