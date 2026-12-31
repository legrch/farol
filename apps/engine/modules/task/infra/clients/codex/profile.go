package codex

import (
	"context"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/infra/child"
)

// ProfileSelection is the comparable selection a profile lifetime seals.
type ProfileSelection struct {
	Selection Selection
	Followup  FollowupQualification
	// Zero leaves the lifetime without stop.
	Interrupt InterruptQualification
	// Zero leaves a handed off task without create and follow-up.
	Message MessageQualification
	// Measured is that of the snapshot.
	Measured bool
}

func (s ProfileSelection) Binding() task.Binding { return s.Selection.Binding }
func (s ProfileSelection) Follows() bool         { return s.Followup != (FollowupQualification{}) }

// Interrupts reports whether stop was independently qualified.
func (s ProfileSelection) Interrupts() bool { return s.Interrupt != (InterruptQualification{}) }

// SelectedProfile returns the concrete selection behind a retained one.
func SelectedProfile(selection clientport.ProfileSelection) ProfileSelection {
	original, _ := selection.(ProfileSelection)
	return original
}

// ProfileClients opens the lifetime's lazy clients. New is the one constructor,
// so composition names the native boundary exactly once.
type ProfileClients struct {
	New func(ProfileSelection, func(context.Context, task.Binding) error, func(context.Context, task.Intent) error) (*Client, error)
}

// Native is what one composition takes from the Codex of its host: the checks
// behind its grants and the clients those grants cover. An executable that one of
// them has read in full is not read again by another while it stays unchanged;
// every start still reads it.
type Native struct {
	// Verifier makes the check of one sealed authority, which keeps what it first
	// saw for as long as it lives.
	Verifier func() SelectionVerifier
	// Clients are inert, each over a boundary of its own.
	Clients *ProfileClients
	// Reads counts the full reads of an executable so far.
	Reads func() int
}

// NewNative is inert.
func NewNative() *Native {
	boundary, reads := nativeBoundaries()
	return &Native{Verifier: func() SelectionVerifier { return boundary() }, Reads: reads, Clients: &ProfileClients{New: func(s ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*Client, error) {
		return New(Options{Selection: s.Selection, Followup: s.Followup, Interrupt: s.Interrupt, Message: s.Message, Measured: s.Measured, Boundary: boundary(), Now: time.Now, Recheck: grant, RecheckDispatch: dispatch})
	}}}
}

// Open hands out the original client itself as the handle, and no handle at all
// rather than a typed nil one.
func (c *ProfileClients) Open(selection clientport.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (clientport.ProfileClient, error) {
	client, err := c.New(SelectedProfile(selection), grant, dispatch)
	if client == nil {
		return nil, err
	}
	return client, err
}

// ProfileAuthority defers the construction of an immutable selection authority
// until the lifetime has accepted the selection.
func ProfileAuthority(o SelectionAuthorityOptions) func() (peer.Authority, error) {
	return func() (peer.Authority, error) {
		selected, err := NewSelectionAuthority(o)
		if err != nil {
			return nil, err
		}
		return selected, nil
	}
}

// ProfileCurrent pairs the sealed selection of an authority with the
// construction of that authority, so the two cannot name different grants.
func ProfileCurrent(o SelectionAuthorityOptions) (clientport.ProfileSelection, func() (peer.Authority, error)) {
	return o.Selected.Profile(), ProfileAuthority(o)
}

// Profile seals the selection and proofs of this snapshot.
func (s AuthoritySnapshot) Profile() ProfileSelection {
	return ProfileSelection{Selection: s.Selection, Followup: s.Followup, Interrupt: s.Interrupt, Message: s.Message, Measured: s.Measured}
}

// ForChat is the provider of a Chat turn's task in a profile lifetime. The
// lifetime's write hook refuses a stop of such a task, and an admitted stop that
// is never sent stays unknown for good, so none is advertised. Whoever stops
// tasks of its own composes its service over the client itself. An absent
// provider stays absent.
func ForChat(provider clientport.Provider) clientport.Provider {
	if child.Missing(provider) {
		return provider
	}
	return chatCodex{provider}
}

type chatCodex struct{ clientport.Provider }

func (c chatCodex) Supports(ctx context.Context, binding task.Binding) (task.Capabilities, error) {
	out, err := c.Provider.Supports(ctx, binding)
	out.Cancel = false
	return out, err
}
