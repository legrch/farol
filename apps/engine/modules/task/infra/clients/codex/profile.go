package codex

import (
	"context"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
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

// ProfileClient returns the concrete original behind a retained handle.
func ProfileClient(client clientport.ProfileClient) *Client {
	original, _ := client.(*Client)
	return original
}

// ProfileAuthority defers the construction of an immutable selection authority
// until the lifetime has accepted the selection.
func ProfileAuthority(o SelectionAuthorityOptions) func() (clientport.ProfileAuthority, error) {
	return func() (clientport.ProfileAuthority, error) {
		selected, err := NewSelectionAuthority(o)
		if err != nil {
			return nil, err
		}
		return selected, nil
	}
}

// ProfileCurrent pairs the sealed selection of an authority with the
// construction of that authority, so the two cannot name different grants.
func ProfileCurrent(o SelectionAuthorityOptions) (clientport.ProfileSelection, func() (clientport.ProfileAuthority, error)) {
	return o.Selected.Profile(), ProfileAuthority(o)
}

// Profile seals the selection and proofs of this snapshot.
func (s AuthoritySnapshot) Profile() ProfileSelection {
	return ProfileSelection{Selection: s.Selection, Followup: s.Followup, Interrupt: s.Interrupt, Message: s.Message, Measured: s.Measured}
}

// PublishedTurn follows one live publication over a fixed host and private
// scratch. Current reads it afresh on every call.
type PublishedTurn struct {
	HostID, ScratchRoot string
	Current             func(ctx context.Context, hostID, scratch string) (AuthoritySnapshot, error)
	Verifier            SelectionVerifier
	Now                 func() time.Time
}

var _ clientport.ProfilePublication = PublishedTurn{}

// Follow reads the publication once for the selection and hands the same read to
// the authority. Actual native qualification and exclusive journal handoff are
// still required.
func (p PublishedTurn) Follow(ctx context.Context, available func(context.Context) error) (clientport.ProfileSelection, func() (clientport.ProfileAuthority, error), error) {
	read := func(ctx context.Context) (AuthoritySnapshot, error) {
		if err := available(ctx); err != nil {
			return AuthoritySnapshot{}, err
		}
		return p.Current(ctx, p.HostID, p.ScratchRoot)
	}
	selected, err := read(ctx)
	if err != nil {
		return nil, nil, err
	}
	selection, authority := ProfileCurrent(SelectionAuthorityOptions{Selected: selected, ReadCurrent: read, Verifier: p.Verifier, Now: p.Now})
	return selection, authority, nil
}

// ProfileRead is one selected read over a live publication. Source identifies
// that publication and Current reads it afresh on every call.
type ProfileRead struct {
	Source              any
	HostID, ScratchRoot string
	// The identity the scratch owner qualified for ScratchRoot.
	ScratchDevice, ScratchInode uint64
	Current                     func(ctx context.Context, hostID, scratch string) (AuthoritySnapshot, controlct.Reference, error)
	// Verifier makes the check of one sealed authority.
	Verifier func() SelectionVerifier
	Now      func() time.Time
}

// Over binds the read to the qualified scratch it was given, identity included.
func (r ProfileRead) Over(root store.SelectedScratch) ProfileRead {
	r.ScratchRoot, r.ScratchDevice, r.ScratchInode = root.Path, root.Device, root.Inode
	return r
}

// Seal captures the publication once. A selected read always has a qualified
// scratch: without its identity there is no read.
func (r ProfileRead) Seal(ctx context.Context) (clientport.ProfileSeal, error) {
	if r.ScratchDevice == 0 || r.ScratchInode == 0 {
		return clientport.ProfileSeal{}, task.ErrIdentity
	}
	snapshot, ref, err := r.Current(ctx, r.HostID, r.ScratchRoot)
	if err != nil {
		return clientport.ProfileSeal{}, err
	}
	selected := readSelection(snapshot.Selection.Binding, ref)
	snapshot = snapshot.WithScratchIdentity(r.ScratchDevice, r.ScratchInode)
	held := snapshot.sealed()
	return clientport.ProfileSeal{
		Selection: ProfileSelection{Selection: snapshot.Selection, Followup: snapshot.Followup, Interrupt: snapshot.Interrupt},
		Source:    r.Source, Snapshot: held, Selected: selected,
		Authority: func(fence func(context.Context) error) (func(context.Context, task.Binding) error, error) {
			read := func(ctx context.Context) (AuthoritySnapshot, error) {
				if err := fence(ctx); err != nil {
					return AuthoritySnapshot{}, err
				}
				current, exact, err := r.Current(ctx, r.HostID, r.ScratchRoot)
				if denied := fence(ctx); denied != nil {
					return AuthoritySnapshot{}, denied
				}
				if err != nil {
					return AuthoritySnapshot{}, err
				}
				if exact != ref {
					return AuthoritySnapshot{}, task.ErrIdentity
				}
				return current.WithScratchIdentity(r.ScratchDevice, r.ScratchInode).sealed(), nil
			}
			var verifier SelectionVerifier
			if r.Verifier != nil {
				verifier = r.Verifier()
			}
			authority, err := NewSelectionAuthority(SelectionAuthorityOptions{Selected: held, ReadCurrent: read, Verifier: verifier, Now: r.Now})
			if err != nil {
				return nil, err
			}
			return authority.Recheck, nil
		},
		Reader: func(client clientport.ProfileClient, grant func(context.Context, task.Binding) error) (any, error) {
			reader, err := NewSelectedThreadReader(ProfileClient(client), selected, func(ctx context.Context, got thread.Selection) error {
				if got != selected {
					return task.ErrIdentity
				}
				return grant(ctx, snapshot.Selection.Binding)
			})
			if err != nil {
				return nil, err
			}
			return reader, nil
		},
	}, nil
}

// publishedRead is the read a current publication names. Without a current owner
// and a grant there is none.
func publishedRead(current bool, granted *AuthoritySnapshot, ref controlct.Reference) (peer.SelectedPublication, error) {
	if !current || granted == nil {
		return peer.SelectedPublication{}, task.ErrUnavailable
	}
	grant := granted.sealed()
	return peer.SelectedPublication{Authority: grant, Binding: grant.Selection.Binding, Reference: selectedReference(ref)}, nil
}

// PublishedOwner reads the publication of one selected read inside gate, whose
// current reports a host slot with a task binding. carried copies what the
// publication names; neither does IO or reenters Task or Computer.
func PublishedOwner(gate func(context.Context, func(current bool) error) error, carried func() (*AuthoritySnapshot, controlct.Reference, error)) peer.SelectedOwner {
	return func(ctx context.Context) (out peer.SelectedPublication, err error) {
		err = gate(ctx, func(current bool) error {
			granted, ref, err := carried()
			if err != nil {
				return err
			}
			out, err = publishedRead(current, granted, ref)
			return err
		})
		return out, err
	}
}

// readSelection is the published form of one bound thread reference.
func readSelection(b task.Binding, ref controlct.Reference) thread.Selection {
	root := func(r task.Root) controlct.Root {
		return controlct.Root{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
	}
	return thread.Selection{Binding: controlct.Binding{
		Provider: controlct.Provider(b.Provider), ProfileID: b.ProfileID, HostID: b.HostID,
		ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, Project: root(b.Project), Writer: root(b.Writer),
		ModelAlias: b.ModelAlias, Model: b.Model, Effort: b.Effort, ConfigDigest: b.ConfigDigest,
	}, Reference: ref}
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
