// Package launch is the inbound adapter of the serve command: it parses and
// checks the trusted desktop launcher's flags, reads the one inherited Shell
// metadata descriptor and hands the passive Launch to the server.
package launch

import (
	"context"

	"github.com/legrch/farol/pkg/profile"
)

// Read is the Task module's selected Codex read as a launch carries it. Its
// zero value is no selection.
type Read interface {
	comparable
	Valid() bool
}

// Launch is supplied by the trusted desktop launcher, over the profile of its
// state directory. The create mode belongs only to a profile no engine has
// served; open never falls back to create.
// Root qualification owns no approval or live membership. HOME is independent
// from the physical profile and selects only the already trusted filesystem port.
type Launch[R Read, S any] struct {
	Profile                   profile.Binding
	OwnerID, ComputerID, Home string
	StoreMode                 string
	// Recovery is an explicit existing-store route, never a constructor fallback.
	StartupMode                   string
	HostLifetimeID, ChildLaunchID string
	PreviousHostDrainConfirmed    bool
	SettingsMutations             bool
	CodexRead                     R
	// StateDirectory is the one directory holding the native profile, the live
	// tasks and the update's promotion lease. serve always names one; a
	// composition of its own may not.
	StateDirectory string `json:",omitempty"`
	// Shell is set only by the bounded inherited-host decoder of serve. It is
	// never read from or written to an encoded launch.
	Shell S `json:"-"`
	// DesktopLifetime are the inherited descriptors of the desktop launcher's two
	// lifetime pipes, the one to write first. Zero when the desktop passed none.
	DesktopLifetime [2]int `json:"-"`
}

// Check refuses, before anything is opened, a launch no native runtime of
// generation may be built from. valid accepts an identifier as the desktop
// wire does. Every refusal is the same invalid profile binding.
func (l Launch[R, S]) Check(ctx context.Context, generation string, valid func(string) bool) error {
	refusal := profile.Fail(profile.Invalid)
	if l.StartupMode != "" && l.StartupMode != "normal" && l.StartupMode != "fresh" {
		return refusal
	}
	if l.StartupMode == "fresh" && (l.PreviousHostDrainConfirmed || l.HostLifetimeID == "" || l.ChildLaunchID == "") {
		return refusal
	}
	var none R
	if l.CodexRead != none && !l.CodexRead.Valid() {
		return refusal
	}
	if l.StateDirectory != "" && !profile.ValidPath(l.StateDirectory) {
		return refusal
	}
	if ctx == nil || ctx.Err() != nil || !valid(l.OwnerID) || !valid(l.ComputerID) || !valid(generation) || !profile.ValidPath(l.Home) || (l.StoreMode != "create" && l.StoreMode != "open") {
		return refusal
	}
	if (l.HostLifetimeID != "" || l.ChildLaunchID != "") && (!valid(l.HostLifetimeID) || !valid(l.ChildLaunchID)) {
		return refusal
	}
	if l.SettingsMutations && l.HostLifetimeID == "" {
		return refusal
	}
	return nil
}

// Settings composes the Settings mutation route of this launch. A launch whose
// profile was not qualified for mutation storage composes none.
func (l Launch[R, S]) Settings(compose func() error) error {
	if !l.SettingsMutations {
		return nil
	}
	return compose()
}

// State composes what lives in this launch's state directory. A launch without
// one composes nothing.
func (l Launch[R, S]) State(compose func(directory string) error) error {
	if l.StateDirectory == "" {
		return nil
	}
	return compose(l.StateDirectory)
}
