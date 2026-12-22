package task

import "github.com/legrch/farol/modules/task/app/port"

// Profile adapts one qualified Task journal to the profile lifetime. Retire
// releases it; a nil Retire leaves nothing to release.
type Profile struct {
	Journal port.AdmissionJournal
	Retire  func() error
}

func (p *Profile) Owner(taskID string) (port.ProfileOwner, error) {
	owner, err := New(p.Journal, taskID)
	if err != nil {
		return nil, err
	}
	return profileOwner{owner}, nil
}

func (p *Profile) Unreadable() bool { return p.Journal.Unreadable() }

func (p *Profile) Close() error {
	if p.Retire == nil {
		return nil
	}
	return p.Retire()
}

// profileOwner is comparable, so its identity is that of the original Owner.
type profileOwner struct{ owner *Owner }

func (o profileOwner) Select(b port.CurrentBinding) (port.SelectedJournal, error) {
	route, err := o.owner.Select(b)
	if err != nil {
		return nil, err
	}
	return route, nil
}

// ProfileRoute returns the concrete original behind a retained route.
func ProfileRoute(route port.SelectedJournal) *Route {
	original, _ := route.(*Route)
	return original
}
