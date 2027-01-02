package settings

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The owner's window preferences and place in setup. They grant nothing.

var steps = []string{"chatgpt", "computer", "connect", "hosts", "verify"}

// General replaces the window preferences.
func General(general *document.Object) Change {
	return func(d *document.Object) (*document.Object, error) {
		return Bumped(d).With("general", general), nil
	}
}

// Visit marks one setup step as seen.
func Visit(id string) Change {
	return func(d *document.Object) (*document.Object, error) {
		if !slices.Contains(steps, id) {
			return nil, domain.ErrSettingsInput
		}
		return Stepped(Bumped(d), id, document.PairOf("visited", true)), nil
	}
}

// Journey moves setup to a step. A finished setup stays finished: reviewing a
// step does not revoke it.
func Journey(current string, dismissed bool) Change {
	return func(d *document.Object) (*document.Object, error) {
		if !slices.Contains(steps, current) {
			return nil, domain.ErrSettingsInput
		}
		next := Stepped(Bumped(d), d.Text("setup.journey.currentStep"), document.PairOf("visited", true))
		next = next.With("setup.journey", document.New(document.PairOf("currentStep", current),
			document.PairOf("dismissed", d.Flag("setup.journey.dismissed") || dismissed)))
		return Stepped(next, current, document.PairOf("visited", true)), nil
	}
}

// Completing reports a first Finish, which alone needs current proof.
func Completing(d *document.Object, dismissed bool) bool {
	return dismissed && !d.Flag("setup.journey.dismissed")
}

// ClearEdit drops the undelivered edit of the historical desktop journal.
func ClearEdit(d *document.Object) (*document.Object, error) {
	return Bumped(d).With("computer.pendingEdit", nil), nil
}

// Historical reports the undelivered edit of operation in the historical
// journal, which alone is cleared here: a Go-owned one has its receipt.
func Historical(d *document.Object, operation string) bool {
	pending := d.At("computer.pendingEdit")
	_, owned := pending.Member("backend")
	return pending != nil && pending.Text("operationId") == operation && !owned
}
