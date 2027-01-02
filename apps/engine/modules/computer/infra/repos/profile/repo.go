// Package profile is the native profile of a state directory, as the kit of
// profiles holds it. Its failures pass as they are.
package profile

import (
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/profile"
	nativeprofile "github.com/legrch/farol/pkg/profile"
)

// Repo opens profiles. The zero value is ready.
type Repo struct{}

var _ repoport.Profiles = Repo{}

// RefuseNewerProfile refuses a profile that a newer build wrote.
func (Repo) RefuseNewerProfile(directory string) error {
	return nativeprofile.RefuseNewer(directory)
}

// ReadComputer is the Computer the profile already names, or none.
func (Repo) ReadComputer(directory string) string {
	return nativeprofile.Recorded(directory)
}

// AdmitHome qualifies the selected HOME.
func (Repo) AdmitHome(home string) error {
	return nativeprofile.AdmitHome(home)
}

// OpenProfile opens the profile of the state directory for the Computer.
func (Repo) OpenProfile(p repoport.OpenProfileParams) (repoport.OpenedProfile, error) {
	opened, err := nativeprofile.Open(p.Directory, p.ComputerID)
	if err != nil {
		return repoport.OpenedProfile{}, err
	}
	return repoport.OpenedProfile{
		Binding:   binding(opened.Binding),
		Create:    opened.Create,
		Mutations: opened.Mutations,
	}, nil
}

// NewID is the identifier of a new Computer.
func (Repo) NewID() string {
	return nativeprofile.NewID()
}

// ValidNewID says whether an identifier may name a new Computer.
func (Repo) ValidNewID(id string) bool {
	return nativeprofile.ValidNewID(id)
}

// binding is the kit's binding as the module holds it.
func binding(b nativeprofile.Binding) profile.Binding {
	return profile.Binding{
		ProfileID: b.ProfileID,
		Root:      b.Root,
		Device:    b.Device,
		Inode:     b.Inode,
	}
}
