package authority

import (
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// CapabilityRefusal is what refuses an admission of kind before a lease is
// derived, nil when the grant has what it needs. fullObservation is the kind of
// an observation that needs full commands on both sides and then Shell. An empty
// catalogue asks no capability.
func CapabilityRefusal(kind, fullObservation Capability, g Grant, a Approval, emptyCatalogue bool) error {
	required := kind
	if kind == fullObservation {
		if g.Commands != FullCommands || a.Commands != FullCommands {
			return Fail("AUTHORITY_COMMAND_DENIED", "task-grant")
		}
		required = Shell
	}
	if !emptyCatalogue && (!slices.Contains(g.Capabilities, required) || kind == NetworkUse) {
		return Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant")
	}
	return nil
}

// RouteRefusal is a route's refusal in the words of an operation on it. No
// unclassified error establishes an absent owner or replay.
func RouteRefusal(err error) error {
	var failure *domain.AuthorityFailure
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
