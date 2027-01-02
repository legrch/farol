package profile

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/profile"
)

// OpenProfileCommand is what a launch says of the profile it opens.
type OpenProfileCommand struct {
	// ComputerID is the Computer the launch claims; empty takes the one the
	// profile or the settings record, else a new one.
	StateDirectory string
	ComputerID     string
	Home           string
	HostLifetimeID string
	// Valid says whether the launch's own check admits its arguments.
	Valid bool
}

// OpenProfileResult is the opened profile.
type OpenProfileResult struct {
	Binding    profile.Binding
	ComputerID string
	// StoreMode is create for a profile no engine has served, else open.
	StoreMode     string
	SavedSettings bool
	// SettingsMutations says that this launch may change the settings.
	SettingsMutations bool
}

// OpenProfile opens the profile of the launch's state directory. What can be refused
// without the profile is refused before anything is made there, and a newer
// build's profile before all of it. Mutation storage is bound to one host and
// one child of it, so a launch that names none gets no guarded mutations and no
// Shell; the settings document is written without one.
func (s *Service) OpenProfile(_ context.Context, cmd OpenProfileCommand) (*OpenProfileResult, error) {
	computer, recorded, err := s.inspect(cmd.StateDirectory, cmd.ComputerID, func() error {
		if !cmd.Valid {
			return domain.ErrProfileBinding
		}
		return s.Profiles.AdmitHome(cmd.Home)
	})
	if err != nil {
		return nil, err
	}
	result := &OpenProfileResult{
		ComputerID:    cmd.ComputerID,
		SavedSettings: recorded,
	}
	if computer != "" {
		result.ComputerID = computer
	} else if result.ComputerID == "" {
		result.ComputerID = s.Profiles.NewID()
	} else if !s.Profiles.ValidNewID(result.ComputerID) {
		return nil, domain.ErrProfileBinding
	}
	opened, err := s.Profiles.OpenProfile(repoport.OpenProfileParams{
		Directory:  cmd.StateDirectory,
		ComputerID: result.ComputerID,
	})
	if err != nil {
		return nil, err
	}
	result.Binding = opened.Binding
	result.StoreMode = "open"
	if opened.Create {
		result.StoreMode = "create"
	}
	result.SettingsMutations = opened.Mutations && cmd.HostLifetimeID != ""
	return result, nil
}
