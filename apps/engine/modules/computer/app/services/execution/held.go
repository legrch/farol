package execution

// Gate is the state gate of the root a route is held for.
type Gate interface {
	Lock()
	Unlock()
}

// Holder keeps the one route an admission of a root installed, under that
// root's state gate. A wire ID selects none of it.
type Holder struct {
	state   Gate
	unknown func() bool
	route   *Route // guarded by state
}

// NewHolder holds no route yet. state is the root's state gate and unknown reads
// the root's uncertainty with that gate held.
func NewHolder(state Gate, unknown func() bool) *Holder {
	return &Holder{state: state, unknown: unknown}
}

// Install replaces the held route. It takes no gate: the caller holds the state
// gate, inside the commit of the admission that selected the route.
func (h *Holder) Install(route *Route) { h.route = route }

// Selected is the installed route of a known root, read under the state gate. An
// unknown root serves none.
func (h *Holder) Selected() (*Route, error) {
	h.state.Lock()
	defer h.state.Unlock()
	if h.unknown() || h.route == nil {
		return nil, unavailable()
	}
	return h.route, nil
}
