package authority

// PublicationIdentity is the exact root identity a publication and its
// renewal belong to: the profile and backend lifetime, and the owner and
// Computer the approval names.
type PublicationIdentity struct {
	ProfileID, BackendGeneration string
	OwnerID, ComputerID          string
}
