package filesystem

import (
	"context"
	"errors"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// removeExact moves one entry into an owned private stage before disposal.
// A displaced entry that is not the checked preimage is retained there and
// the operation remains unknown. This is not an atomic hash-and-delete against
// external writers with access to the staged inode or directory.
func (m *Mutable) removeExact(ctx context.Context, request clientport.MutationRequest, walk *mutationWalk, parent int, leaf string, previous fileVersion, expected *string) (err error) {
	if err = checkMutation(ctx, request, walk); err != nil {
		return err
	}
	name, stage, directory, err := m.openStage(parent)
	if err != nil {
		return err
	}
	defer m.fs.close(stage)
	moved := false
	cleanable := true
	defer func() {
		if !cleanable || moved {
			return
		}
		if !m.removeStage(parent, name, stage, directory) || m.fs.sync(parent) != nil {
			err = mutationError("MUTATION_OUTCOME_UNKNOWN")
		}
	}()
	const candidate = "candidate"
	uncertain, err := withMutationPublication(ctx, request, walk, func() error {
		if !m.stageHeld(parent, name, directory) {
			cleanable = false
			return mutationError("MUTATION_OUTCOME_UNKNOWN")
		}
		current, lookupErr := m.fs.lstat(parent, leaf)
		if lookupErr != nil || current != previous {
			return refusal("WORKSPACE_MUTATION_CONFLICT")
		}
		if moveErr := m.fs.moveExclusive(parent, leaf, stage, candidate); moveErr != nil {
			if deterministicNoEffect(moveErr) {
				return refusal("WORKSPACE_MUTATION_CONFLICT")
			}
			cleanable = false
			return mutationError("MUTATION_OUTCOME_UNKNOWN")
		}
		moved = true
		if !m.stageHeld(parent, name, directory) || !m.checkedOriginal(stage, candidate, previous, expected) {
			return mutationError("MUTATION_OUTCOME_UNKNOWN")
		}
		return nil
	})
	if uncertain {
		cleanable = false
	}
	if uncertain || err != nil {
		return err
	}
	if checkMutation(ctx, request, walk) != nil || !m.stageHeld(parent, name, directory) || !m.checkedOriginal(stage, candidate, previous, expected) || !m.discard(stage, candidate, previous) {
		return mutationError("MUTATION_OUTCOME_UNKNOWN")
	}
	if m.fs.sync(stage) != nil || !m.removeStage(parent, name, stage, directory) || m.fs.sync(parent) != nil {
		return mutationError("MUTATION_OUTCOME_UNKNOWN")
	}
	if checkMutation(ctx, request, walk) != nil {
		return mutationError("MUTATION_OUTCOME_UNKNOWN")
	}
	if _, lookupErr := m.fs.lstat(parent, leaf); !errors.Is(lookupErr, unix.ENOENT) {
		return mutationError("MUTATION_OUTCOME_UNKNOWN")
	}
	return nil
}
