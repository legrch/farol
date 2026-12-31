package connector

import (
	"slices"

	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Owned refuses a composition that lacks one of its concrete owners.
// Composition reports each one's presence before it is boxed into a port.
func Owned(present ...bool) error {
	if slices.Contains(present, false) {
		return workspacedomain.Unavailable()
	}
	return nil
}

// ChatHost is what composition reads of the Chat host whose turns the read
// intents of a root become.
type ChatHost struct {
	Facade bool
	Peer   wire.Context
	Owner  string
}

// Serves refuses a Chat host without its facade, or one of another backend or
// owner than the Computer root.
func (h ChatHost) Serves(peer wire.Context, owner string) error {
	if !h.Facade || h.Peer != peer || h.Owner != owner {
		return workspacedomain.Unavailable()
	}
	return nil
}

// CompositionFailure keeps internal owner and journal failures inside Computer.
func CompositionFailure(err error) error {
	if err != nil {
		return workspacedomain.Unavailable()
	}
	return nil
}
