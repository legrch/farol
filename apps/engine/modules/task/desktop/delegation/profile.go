package delegation

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/profile"
)

// Registry is the identity of the Chat registry a lifetime is joined to.
type Registry interface {
	Peer() wire.Context
	Owner() string
}

// Bound reports that this desktop peer, owner and Chat registry still name one
// backend.
func Bound(peer wire.Context, owner string, chat Registry) bool {
	return envelope.ValidateValue("Context", peer) == nil && envelope.ValidID(owner) && !Missing(chat) && chat.Peer() == peer && chat.Owner() == owner
}

// TaskChild is the qualified profile's fixed Task directory, read afresh on
// every call.
type TaskChild interface {
	TaskRoot() (profile.Root, error)
}

// Owed asks unfinished of the profile's Task child, when it is called. A child
// that cannot be named owes nothing.
func Owed(child TaskChild, unfinished func(profile.Root) bool) func() bool {
	return func() bool {
		if Missing(child) {
			return false
		}
		root, err := child.TaskRoot()
		return err == nil && unfinished(root)
	}
}

// The three answers of HandedOff.
const (
	handedOffNone    = "none"
	handedOffSome    = "some"
	handedOffUnknown = "unknown"
)

// HandedOff says whether a handed off task is unfinished, for what must not go on
// over one. look tells of the journal in the profile's Task child: whether such a
// task is there, whether any was ever handed off, and whether that is all there is
// to know. What is not all, or a child that cannot be named, is unknown only where
// serves says that this run turned the handoff on, or where a task was handed off
// before: elsewhere nothing tells that the handoff was ever used, and nothing is
// held back for it.
func HandedOff(child TaskChild, look func(profile.Root) (unfinished, ever, whole bool), serves func() bool) func() string {
	return func() string {
		var unfinished, ever, whole bool
		if !Missing(child) {
			if root, err := child.TaskRoot(); err == nil {
				unfinished, ever, whole = look(root)
			}
		}
		switch {
		case unfinished:
			return handedOffSome
		case !whole && (ever || serves()):
			return handedOffUnknown
		}
		return handedOffNone
	}
}

// OpenChild opens the journal of the selected profile's Task child and never
// creates a missing one. The child is read before and after opening: a journal
// over a child that changed is released and never used.
func OpenChild[J interface{ Close() error }](bound bool, profileID string, child TaskChild, open func(profile.Root) (J, error)) (journal J, err error) {
	var none J
	if !bound || Missing(child) {
		return none, &Failure{"TASK_RUNTIME_INPUT_INVALID"}
	}
	root, err := child.TaskRoot()
	if err != nil || root.ProfileID != profileID {
		return none, &Failure{"TASK_RUNTIME_OWNER_UNAVAILABLE"}
	}
	journal, err = open(root)
	if err != nil {
		return none, RuntimeFailure(err)
	}
	current, err := child.TaskRoot()
	if err != nil || current != root {
		refused := &Failure{"TASK_RUNTIME_OWNER_UNAVAILABLE"}
		// Joined with a failed release it no longer answers Refused, and reads as
		// unknown; a released journal leaves the plain refusal.
		if unreleased := journal.Close(); unreleased != nil {
			return none, errors.Join(refused, unreleased)
		}
		return none, refused
	}
	return journal, nil
}

// Select composes the selected turn's facade inside Task's selection: build
// runs over the retained route and original client, and nothing is retained
// unless it succeeds. An absent lifetime is a refused input.
func Select(ctx context.Context, present bool, lifetime *profilesvc.Service, turn capability.ProfileTurn, build func(repo.SelectedJournal, clientport.ProfileClient, peerport.Authority) (*Ingress, error)) (*Ingress, error) {
	if !present {
		return nil, &Failure{"TASK_RUNTIME_INPUT_INVALID"}
	}
	var ingress *Ingress
	_, err := lifetime.Select(ctx, profilesvc.SelectCommand{Turn: turn,
		Build: func(route repo.SelectedJournal, client clientport.ProfileClient, authority peerport.Authority) (any, error) {
			built, err := build(route, client, authority)
			if err != nil {
				return nil, err
			}
			ingress = built
			return built.Control(), nil
		},
	})
	if err != nil {
		return nil, err
	}
	return ingress, nil
}

// ChatCodex is the provider of a Chat turn's task in a profile lifetime. The
// lifetime's write hook refuses a stop of such a task, and an admitted stop that
// is never sent stays unknown for good, so none is advertised. Whoever stops
// tasks of its own composes its service over the client itself. An absent
// provider stays absent.
func ChatCodex(provider Codex) Codex {
	if Missing(provider) {
		return provider
	}
	return chatCodex{provider}
}

type chatCodex struct{ Codex }

func (c chatCodex) Supports(ctx context.Context, binding task.Binding) (task.Capabilities, error) {
	out, err := c.Codex.Supports(ctx, binding)
	out.Cancel = false
	return out, err
}

// Retire closes a lifetime. An absent one has nothing to retire.
func Retire(ctx context.Context, present bool, lifetime *profilesvc.Service) error {
	if !present {
		return nil
	}
	_, err := lifetime.Close(ctx, profilesvc.CloseCommand{})
	return err
}

// Held reads what composition's holder retains. An absent holder retains
// nothing.
func Held[H, V any](holder *H, read func(*H) V) (held V) {
	if holder != nil {
		held = read(holder)
	}
	return held
}
