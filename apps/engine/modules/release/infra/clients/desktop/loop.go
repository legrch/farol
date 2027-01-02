package desktop

// Loop runs a launcher that has no event loop of its own on the caller.
func Loop(run func() int) int {
	return run()
}
