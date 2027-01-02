package registry

import (
	"context"
	"errors"
	"slices"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

var (
	errKept    = errors.New("the state before the save is still stored")
	errCrossed = errors.New("the stored state is neither the new one nor the old one")
)

// ConfirmRegistry reads the target on the held directory and, only where it is next,
// syncs the directory: a state that can be read is not yet one that survives a
// crash.
func (o *owned) ConfirmRegistry(ctx context.Context, p repoport.ConfirmRegistryParams) error {
	o.calls.Lock()
	defer o.calls.Unlock()
	if err := o.usable(ctx); err != nil {
		return unknown(err)
	}
	got, found, err := o.load()
	switch {
	case err != nil:
		return unknown(err)
	case found && same(got, p.Next):
		if err := o.held.sync(); err != nil {
			return unknown(err)
		}
		return nil
	case !found && p.Previous == nil, found && p.Previous != nil && same(got, *p.Previous):
		return unsaved(errKept)
	}
	return unknown(errCrossed)
}

func same(a, b conversation.Stored) bool {
	return a.Revision == b.Revision && slices.Equal(a.Tasks, b.Tasks)
}
