// Package sweep removes the application images that nothing can still need once a
// start has settled. A call handles at most one image, and asks everything that
// lets it go again for that one: the desktop may begin an update between two calls.
// Doubt keeps an image, and the next start asks again.
package sweep

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
)

var (
	errBegun = errors.New("an update has begun")
	errOpen  = errors.New("an update is not over")
	errInUse = errors.New("in use")
)

// Service sweeps one profile. Its caller runs one operation at a time.
type Service struct {
	disk client.SweepDisk
	// tried are the images this run of the core has handled, whatever name they
	// have by now, said what it has already told.
	tried map[delivery.Identity]bool
	said  map[string]bool
}

// New composes the service.
func New(disk client.SweepDisk) *Service {
	return &Service{disk: disk, tried: map[delivery.Identity]bool{}, said: map[string]bool{}}
}

// NextCommand is what only the desktop knows. Digest is that of the running build
// as its accepted source; it is measured, so it is empty until Next asked for it.
// Build is what the running build says it is.
type NextCommand struct{ Root, Codex, Build, Digest string }

// NextResult says whether another call may remove more, and whether that call needs
// the digest of the running build. Kept says why an image stays, for the log.
type NextResult struct {
	More, Digest bool
	Kept         []string
}

// Next removes one image, or says why nothing was removed.
func (s *Service) Next(ctx context.Context, command NextCommand) (*NextResult, error) {
	root, err := s.disk.Open(command.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if resting, err := root.Resting(); err != nil {
		return &NextResult{Kept: s.tell("the update records cannot be read: " + err.Error())}, nil
	} else if !resting {
		return &NextResult{Kept: s.tell("every image: " + errOpen.Error())}, nil
	}
	found, err := root.Settle(ctx)
	if err != nil {
		return nil, err
	}
	kept := s.tell(found.Kept...)
	left := slices.DeleteFunc(found.Images, func(image sweep.Image) bool {
		if !image.Over() {
			kept = append(kept, s.tell(image.Path()+": "+errOpen.Error())...)
			return true
		}
		return s.tried[image.Is] || image.Own(command.Digest)
	})
	// A removal that has begun is finished first: it needs no digest.
	begun := func(image sweep.Image) bool { return image.Retired != "" }
	at := max(0, slices.IndexFunc(left, begun))
	needs := sweep.Needs(left, command.Build)
	switch {
	case len(left) == 0, command.Digest == "" && !needs && !begun(left[at]):
		return &NextResult{Kept: kept}, nil
	case command.Digest == "" && !begun(left[at]):
		return &NextResult{More: true, Digest: true, Kept: kept}, nil
	}
	image := left[at]
	s.tried[image.Is] = true
	if err := s.remove(ctx, root, image, command.Codex); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		kept = append(kept, s.tell(image.Path()+": "+err.Error())...)
	}
	return &NextResult{More: len(left) > 1, Kept: kept}, nil
}

// tell is what was not said before.
func (s *Service) tell(all ...string) []string {
	var fresh []string
	for _, one := range all {
		// An error made of several has a line for each.
		one = strings.ReplaceAll(one, "\n", ", ")
		if !s.said[one] {
			s.said[one] = true
			fresh = append(fresh, one)
		}
	}
	return fresh
}

func (s *Service) remove(ctx context.Context, root client.SweepRoot, image sweep.Image, codex string) error {
	// What takes long comes first, so that little time is left between the last
	// answers and the rename.
	if err := root.Whole(ctx, image); err != nil {
		return err
	}
	if err := unused(ctx, root, image); err != nil {
		return err
	}
	if err := allowed(ctx, root, image, codex); err != nil {
		return err
	}
	if image.Retired == "" {
		retired, err := root.Retire(image)
		if err != nil {
			return err
		}
		// A process that began meanwhile has the image under one of its names, and
		// while they were listed everything else may have changed.
		err = unused(ctx, root, retired)
		if err == nil {
			err = allowed(ctx, root, retired, codex)
		}
		if err != nil {
			return errors.Join(err, root.Restore(retired))
		}
		image = retired
	}
	return root.Remove(ctx, image)
}

func unused(ctx context.Context, root client.SweepRoot, image sweep.Image) error {
	paths, err := root.Used(ctx)
	if err != nil {
		return err
	}
	if image.UsedBy(paths) {
		return errInUse
	}
	return nil
}

func allowed(ctx context.Context, root client.SweepRoot, image sweep.Image, codex string) error {
	if image.Folder != sweep.Captures {
		phase, err := root.Phase(image)
		if err != nil {
			return err
		}
		if !sweep.Finished(phase) {
			return errOpen
		}
	}
	configuration, err := root.Configuration(ctx, codex)
	if err != nil {
		return err
	}
	if image.NamedIn(configuration) {
		return errInUse
	}
	resting, err := root.Resting()
	if err != nil {
		return err
	}
	if !resting {
		return errBegun
	}
	return nil
}
