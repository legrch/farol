package tunnel

// Running reports a tunnel client under way, as the folder commands ask before
// they withdraw or verify a folder. Without an owner there is none.
func (a *Adapter) Running() bool {
	a.mutex.Lock()
	owner := a.owner
	a.mutex.Unlock()
	return owner != nil && owner.State().Running
}
