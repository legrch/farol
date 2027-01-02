// Package drain ends one run of the engine, so that the next one can take over.
// It owns the order: which owner is sealed, joined, frozen and released before
// which, and where a failure stops the rest. The owners are given to it as
// steps, named by what they end.
package drain

import (
	"context"
	"errors"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// errUnnamed is a step that was not given. Whether an owner exists is decided
// inside its step, so a missing one is a mistake of composition, and passing over
// it would report an owner ended that was not.
var errUnnamed = errors.New("drain: an owner has no step")

// Step ends, seals or releases something of one owner. Every step is given, also
// for an owner that this run never made: a nil step fails.
type Step func(context.Context) error

func (s Step) run(ctx context.Context) error {
	if s == nil {
		return errUnnamed
	}
	return s(ctx)
}

// History is the authority to read the saved history. It goes first: in a close
// while the lifetime is still live, and in a retirement before any retirement IO,
// which releases its gate before the capture takes the handoff gate, so the two
// are never locked in reverse order.
type History struct {
	Revoke Step
}

// Lifetime is the shared context of the run. A close cancels it after the history
// reads are revoked and before any owner is released.
type Lifetime struct {
	Cancel Step
}

// Handoff is the handoff of tasks. Settle asks it to take no more calls; Retire
// ends it, which joins its calls, ends its lifetime and lets go of the scratch,
// and tells every asker what the first end came to. A retirement retires it
// first, for Task's clients and every handoff call must be joined before Chat
// retirement can snapshot or publish any receipt.
type Handoff struct {
	Settle Step
	Retire Step
}

// Guide is what Farol starts and checks by itself. It is sealed before the
// connection is closed, so that nothing is started any more, and closed after.
type Guide struct {
	Seal  Step
	Close Step
}

// Local ends the connector before withdrawal. The process ledger owns any late proof.
type Local struct {
	Stop Step
}

// Connection is what Farol does by itself with the connection. Closing it stops
// no connector: the tunnel ends with its own owner.
type Connection struct {
	Close Step
}

// Settings is the settings document. StopOwnWork ends what a start or a
// publication would write to, before anything is frozen. Retire ends the waits
// for the document.
type Settings struct {
	StopOwnWork Step
	Retire      Step
}

// Publication is what this run published to the host. A close withdraws it before
// it waits for the end of the handoff, so a handoff that ends slowly is never
// waited for under a live one. A retirement joins all original publication and
// admission IO and then closes its owner for good, before any retirement
// snapshot; a later negative withdrawal stays possible, never a publication.
type Publication struct {
	Withdraw Step
	Freeze   Step
}

// Delivery is the delivery of settings to the host.
type Delivery struct {
	Freeze Step
}

// Processes are the commands under way.
type Processes struct {
	Drain Step
}

// Mutations are the edits and commands on record.
type Mutations struct {
	Retire Step
}

// Connector is the connector of this run.
type Connector struct {
	Shutdown Step
}

// Chat is the admission and the retirement of Chat.
type Chat struct {
	// Freeze takes no further admission.
	Freeze Step
	// Retire retires the Chat journal and returns the clean retirement.
	Retire func(context.Context) (repoport.CleanRetirement, error)
}

// Browser is the browser's polling.
type Browser struct {
	Quiesce Step
}

// Contexts takes no further recovery or removal of the contexts, and joins those
// under way: no write follows it.
type Contexts struct {
	Seal Step
}

// Tabs are the contexts and the live tasks. They go once all work of the run is
// joined, and before the claim and the profile, which a successor takes first.
type Tabs struct {
	Close Step
}

// Results is the durable result store of Chat.
type Results struct {
	Close Step
}

// Journal is the Chat journal.
type Journal struct {
	Close Step
}

// Tunnel is the tunnel client of this run. Closing it joins its calls.
type Tunnel struct {
	Close Step
}

// Store is the profile's access store, which the next core takes before it
// settles what this one left unknown.
type Store struct {
	Close Step
}

// Claims are what a successor takes after the store, in the order it asks:
// Chat's root, held by the handoff repository or by a fresh session, then the
// settings mutations.
type Claims struct {
	Handoff   Step
	Session   Step
	Mutations Step
}

// Profile is the qualified profile, the last to be released.
type Profile struct {
	Close Step
}

// Deps are the owners of one run.
type Deps struct {
	// Once runs the release of a close one time, refuses new work from before its
	// start, and gives every concurrent or later caller the error of that one run.
	Once func(release func() error) error
	// WithTimeout makes the context of a bound that a step's rule sets.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	// Stopped is told last how the close ended.
	Stopped func(closed error)

	History     History
	Lifetime    Lifetime
	Handoff     Handoff
	Guide       Guide
	Local       Local
	Connection  Connection
	Settings    Settings
	Publication Publication
	Delivery    Delivery
	Processes   Processes
	Mutations   Mutations
	Connector   Connector
	Chat        Chat
	Browser     Browser
	Contexts    Contexts
	Tabs        Tabs
	Results     Results
	Journal     Journal
	Tunnel      Tunnel
	Store       Store
	Claims      Claims
	Profile     Profile
}

// Capability ends one run.
type Capability struct {
	deps Deps
}

func New(deps Deps) *Capability {
	return &Capability{deps: deps}
}

// inOrder runs the steps one after another. The first failed step ends it.
func inOrder(ctx context.Context, steps ...Step) error {
	for _, step := range steps {
		if err := step.run(ctx); err != nil {
			return err
		}
	}
	return nil
}
