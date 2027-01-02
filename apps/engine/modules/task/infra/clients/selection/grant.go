package selection

import (
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
)

// ProfileSelection is the comparable selection a profile lifetime seals.
type ProfileSelection struct {
	Selection Selection
	Followup  FollowupQualification
	// Zero leaves the lifetime without stop.
	Interrupt InterruptQualification
	// Zero leaves a handed off task without create and follow-up.
	Message MessageQualification
	// Measured is that of the snapshot.
	Measured bool
}

// SelectedProfile returns the concrete selection behind a retained one.
func SelectedProfile(selection clientport.ProfileSelection) ProfileSelection {
	original, _ := selection.(ProfileSelection)
	return original
}

// ProfileAuthority defers the construction of an immutable selection authority
// until the lifetime has accepted the selection.
func ProfileAuthority(o SelectionAuthorityOptions) func() (peerport.Authority, error) {
	return func() (peerport.Authority, error) {
		selected, err := NewSelectionAuthority(o)
		if err != nil {
			return nil, err
		}
		return selected, nil
	}
}

// ProfileCurrent pairs the sealed selection of an authority with the
// construction of that authority, so the two cannot name different grants.
func ProfileCurrent(o SelectionAuthorityOptions) (clientport.ProfileSelection, func() (peerport.Authority, error)) {
	return Profile(o.Selected), ProfileAuthority(o)
}

// Profile seals the selection and proofs of this snapshot.
func Profile(s AuthoritySnapshot) ProfileSelection {
	return ProfileSelection{
		Selection: s.Selection,
		Followup:  s.Followup,
		Interrupt: s.Interrupt,
		Message:   s.Message,
		Measured:  s.Measured,
	}
}
