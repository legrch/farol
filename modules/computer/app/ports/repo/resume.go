package repo

// ResumeMarker is the one mark of a launch root that no start of Farol's own may
// follow: the owner took something back that the settings could not record. Only
// its presence says anything, and one that cannot be read holds.
type ResumeMarker interface {
	// Hold leaves the mark; one that is there already is success.
	Hold() error
	Held() (bool, error)
	// Release removes it; none is success.
	Release() error
}
