package capability

// Run refuses new work before release starts and gives every caller the
// result of the one release.
type Run interface {
	Close(release func() error) error
}

// Listener hears the outcome after the run closes.
type Listener interface {
	Stopped(error)
}
