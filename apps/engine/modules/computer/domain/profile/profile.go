// Package profile rules which Computer the profile of a state directory
// belongs to, and why a launch is refused before or while it is opened.
package profile

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// Computer is the Computer of a state directory, from what the launch claims,
// the profile records and the saved settings document names; each may be empty.
// The profile and the document must agree, and a claim must agree with them.
// An empty answer says that neither names one, so that the claimed Computer, or
// one made now, is a new one.
func Computer(claimed, recorded, saved string) (string, error) {
	held := recorded
	if held == "" {
		held = saved
	}
	if saved != "" && saved != held {
		return "", domain.ErrProfileComputer
	}
	if claimed != "" && held != "" && claimed != held {
		return "", domain.ErrProfileComputer
	}
	return held, nil
}
