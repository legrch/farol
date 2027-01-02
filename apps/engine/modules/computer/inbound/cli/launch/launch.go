// Package launch is the inbound adapter of the serve command: it parses and
// checks the trusted desktop launcher's flags, reads the one inherited Shell
// metadata descriptor and hands the passive Launch to the server.
package launch

import (
	"cmp"
	"context"

	"github.com/legrch/farol/pkg/profile"
)

// Read is the Task module's selected Codex host slot as a launch carries it. Its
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
	Profile    profile.Binding
	OwnerID    string
	ComputerID string
	Home       string
	StoreMode  string
	// Recovery is an explicit existing-store route, never a constructor fallback.
	StartupMode                string
	HostLifetimeID             string
	ChildLaunchID              string
	PreviousHostDrainConfirmed bool
	SettingsMutations          bool
	SavedSettings              bool
	CodexRead                  R
	// StateDirectory is the one directory holding the native profile, the live
	// tasks and the shared admission lease. serve always names one; a
	// composition of its own may not.
	StateDirectory   string `json:",omitempty"`
	BuildEnvironment string `json:"-"`
	AccountHome      string `json:"-"`
	// Shell is set only by the bounded inherited-host decoder of serve. It is
	// never read from or written to an encoded launch.
	Shell S `json:"-"`
}

// Arguments refuses what the launcher said that no profile could make right, so
// that nothing is made for such a launch. valid accepts an identifier as the
// desktop wire does; an empty Computer is one the profile is left to say.
func (l Launch[R, S]) Arguments(valid func(string) bool) error {
	refusal := profile.Fail(profile.Invalid)
	if l.StartupMode != "" && l.StartupMode != "normal" && l.StartupMode != "fresh" {
		return refusal
	}
	if l.Fresh() && (l.PreviousHostDrainConfirmed || l.HostLifetimeID == "" || l.ChildLaunchID == "") {
		return refusal
	}
	if !validModel(l.StateDirectory != "", l.BuildEnvironment, l.AccountHome) {
		return refusal
	}
	var none R
	if l.CodexRead != none && !l.CodexRead.Valid() {
		return refusal
	}
	if l.StateDirectory != "" && !profile.ValidPath(l.StateDirectory) {
		return refusal
	}
	if !valid(l.OwnerID) || l.ComputerID != "" && !valid(l.ComputerID) || !profile.ValidPath(l.Home) {
		return refusal
	}
	if (l.HostLifetimeID != "" || l.ChildLaunchID != "") && (!valid(l.HostLifetimeID) || !valid(l.ChildLaunchID)) {
		return refusal
	}
	return nil
}

// Check refuses, before anything is opened, a launch no native runtime of
// generation may be built from. Every refusal is the same invalid profile
// binding.
func (l Launch[R, S]) Check(ctx context.Context, generation string, valid func(string) bool) error {
	refusal := profile.Fail(profile.Invalid)
	if err := l.Arguments(valid); err != nil {
		return err
	}
	if ctx == nil || ctx.Err() != nil || !valid(l.ComputerID) || !valid(generation) || (l.StoreMode != "create" && l.StoreMode != "open") {
		return refusal
	}
	if l.SettingsMutations && l.HostLifetimeID == "" {
		return refusal
	}
	return nil
}

// Fresh selects the launch that must claim a new session.
func (l Launch[R, S]) Fresh() bool {
	return l.StartupMode == "fresh"
}

// Needs are the owners that only some launches need before they can serve. No
// launch needs a live connection.
type Needs struct {
	// Session is a fresh session, State what lives in a state directory,
	// Mutations the mutation storage and Read the coding tasks.
	Session   bool
	State     bool
	Mutations bool
	Read      bool
}

// Required says which of those owners this launch needs.
func (l Launch[R, S]) Required() Needs {
	var none R
	return Needs{
		Session:   l.Fresh(),
		State:     l.StateDirectory != "",
		Mutations: l.SettingsMutations,
		Read:      l.CodexRead != none,
	}
}

// Mutations says whether this launch's profile takes mutations; a serve without
// a launch has no profile that could.
func (l *Launch[R, S]) Mutations() bool {
	return l != nil && l.SettingsMutations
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

// Model supplies the profile facts only for a channel selected at launch.
func (l Launch[R, S]) Model(compose func(build, home string)) {
	if l.BuildEnvironment != "" {
		compose(l.BuildEnvironment, cmp.Or(l.AccountHome, l.Home))
	}
}

func validModel(native bool, build, account string) bool {
	if !native {
		return build == "" && account == ""
	}
	if account != "" && (build != "preview" || !profile.ValidPath(account)) {
		return false
	}
	switch build {
	case "", "dev", "preview", "owner-preview":
		return true
	default:
		return false
	}
}
