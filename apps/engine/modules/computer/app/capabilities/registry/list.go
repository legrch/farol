package registry

// List is the result of tools/list as JSON.
func (r *connection) List() []byte { return r.list }
