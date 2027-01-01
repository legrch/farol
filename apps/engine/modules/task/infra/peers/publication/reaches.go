package publication

// Reaches says that Stopping can look for Codex.
func (o Owners) Reaches() bool {
	return o.Reach != nil
}
