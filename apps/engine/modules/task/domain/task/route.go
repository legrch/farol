package task

// RouteStatus is what became of a change of the saved Task route. The zero value
// is no answer.
type RouteStatus uint8

const (
	RouteDone RouteStatus = iota + 1
	// RouteRefused: nothing was saved.
	RouteRefused
	// RouteUnknown: it may be saved. It is never retried.
	RouteUnknown
)
