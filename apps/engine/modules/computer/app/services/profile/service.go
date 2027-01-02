// Package profile opens the profile of a launch: which Computer it belongs to,
// in which order it is refused, whether it is created or opened and whether it
// takes mutations.
package profile

import (
	"errors"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/profile"
)

// Deps are the profile of a state directory and its saved settings.
type Deps struct {
	Profiles repoport.Profiles
	// Saved is the Computer the saved settings document of a state directory
	// names, or none where no document is saved. It only reads, and answers
	// domain.ErrProfileStorage where there is no state directory.
	Saved repoport.SavedSettings
}

// Service opens profiles.
type Service struct {
	Deps
}

// New composes the service; it touches nothing until it is called.
func New(d Deps) *Service {
	return &Service{Deps: d}
}

// inspect reads the recorded Computer and whether settings were saved, and
// answers the Computer of the directory for the claimed one. Only a native
// launch has arguments to check. A newer profile takes precedence.
func (s *Service) inspect(directory, claimed string, validate func() error) (string, bool, error) {
	if err := s.Profiles.RefuseNewerProfile(directory); err != nil {
		return "", false, err
	}
	if validate != nil {
		if err := validate(); err != nil {
			return "", false, err
		}
	}
	document, err := s.Saved.SavedComputer(directory)
	if errors.Is(err, domain.ErrProfileStorage) {
		return "", false, domain.ErrProfileStorage
	}
	if err != nil {
		return "", false, profile.DocumentFailure(err)
	}
	held, err := profile.Computer(claimed, s.Profiles.ReadComputer(directory), document)
	if err != nil {
		return "", false, err
	}
	return held, document != "", nil
}
