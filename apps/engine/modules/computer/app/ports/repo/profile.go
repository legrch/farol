package repo

import "github.com/legrch/farol/apps/engine/modules/computer/domain/profile"

// Profiles is the native profile of a state directory.
type Profiles interface {
	// RefuseNewerProfile refuses a profile that a newer build wrote. It makes nothing.
	RefuseNewerProfile(directory string) error
	// ReadComputer is the Computer the profile already names, or none.
	ReadComputer(directory string) string
	// AdmitHome refuses a HOME that no launch may select.
	AdmitHome(home string) error
	// OpenProfile opens the profile for the Computer and makes what a profile no
	// engine has served still lacks.
	OpenProfile(OpenProfileParams) (OpenedProfile, error)
	// NewID is the identifier of a new Computer.
	NewID() string
	// ValidNewID says whether an identifier may name a new Computer.
	ValidNewID(string) bool
}

type OpenProfileParams struct {
	Directory  string
	ComputerID string
}

// OpenedProfile is the profile of one state directory.
type OpenedProfile struct {
	Binding profile.Binding
	// Create says that no engine has served the profile, Mutations that it may
	// be written by settings mutations.
	Create    bool
	Mutations bool
}

type SavedSettings interface {
	SavedComputer(directory string) (string, error)
}
