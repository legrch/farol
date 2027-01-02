package codex

// ProfileOrigin names the profile, backend and owner a publication was
// published by. Task only compares it with its own lifetime; the zero value is
// no lifetime's.
type ProfileOrigin struct {
	ProfileID         string
	BackendGeneration string
	OwnerID           string
}
