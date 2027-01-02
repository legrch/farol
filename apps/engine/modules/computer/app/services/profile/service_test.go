package profile

import (
	"errors"
	"slices"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// fake is one state directory, with what is asked of it in order.
type fake struct {
	calls      []string
	recorded   string
	saved      string
	made       string
	opened     repoport.OpenedProfile
	newer      error
	home       error
	unread     error
	unopenable error
	invalidNew bool
}

func (f *fake) asked(call string) {
	f.calls = append(f.calls, call)
}

func (f *fake) RefuseNewerProfile(string) error {
	f.asked("newer")
	return f.newer
}

func (f *fake) ReadComputer(string) string {
	f.asked("recorded")
	return f.recorded
}

func (f *fake) AdmitHome(string) error {
	f.asked("home")
	return f.home
}

func (f *fake) OpenProfile(p repoport.OpenProfileParams) (repoport.OpenedProfile, error) {
	f.asked("open " + p.ComputerID)
	return f.opened, f.unopenable
}

func (f *fake) NewID() string {
	f.asked("new")
	return f.made
}

func (f *fake) ValidNewID(string) bool {
	f.asked("valid")
	return !f.invalidNew
}

func (f *fake) service() *Service {
	return New(Deps{
		Profiles: f,
		Saved: savedSettings(func(string) (string, error) {
			f.asked("saved")
			return f.saved, f.unread
		}),
	})
}

// A newer profile takes precedence over the arguments, and the settings are
// read before the profile's record.
func TestInspectionChecksTheArgumentsBetweenTheProfileAndTheSettings(t *testing.T) {
	f := &fake{recorded: "r"}
	refused := errors.New("refused")
	validate := func() error {
		f.asked("arguments")
		return nil
	}
	if computer, saved, err := f.service().inspect("/state", "r", validate); computer != "r" || saved || err != nil ||
		!slices.Equal(f.calls, []string{"newer", "arguments", "saved", "recorded"}) {
		t.Fatal(computer, saved, err, f.calls)
	}
	f = &fake{newer: refused}
	if _, _, err := f.service().inspect("/state", "", validate); err != refused || !slices.Equal(f.calls, []string{"newer"}) {
		t.Fatal(err, f.calls)
	}
}

type savedSettings func(string) (string, error)

func (f savedSettings) SavedComputer(directory string) (string, error) {
	return f(directory)
}
