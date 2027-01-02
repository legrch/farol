package root

import (
	"context"
	"testing"

	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/pkg/fake"
)

// opening doubles the ports of the session that one Open asks. The root under
// test is its claim set and journal.
type opening struct {
	capabilityport.ConnectorParticipant
	clientport.ConnectorObserver[*Parts[methods]]
	slot  *sessioncap.Slot[*Parts[methods]]
	ended []string
}

type revocation struct{}

func (revocation) Close() {}

func (*opening) Publish(context.Context) error  { return nil }
func (*opening) Withdraw(context.Context) error { return nil }
func (*opening) ExecutionCeiling(context.Context) (*connector.ExecutionCeiling, error) {
	return &connector.ExecutionCeiling{}, nil
}
func (*opening) Reconnect(context.Context) (*authority.Binding, error) { return nil, nil }
func (*opening) SettingsCurrent(context.Context, identity.Publication) error {
	return nil
}
func (*opening) RefreshApproval(context.Context) error { return nil }
func (*opening) WithApproval(_ context.Context, params capabilityport.WithApprovalParams) error {
	inspect := params.Inspect

	return inspect(&authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 1,
	})
}
func (*opening) HoldPublication(run func() error) error { return run() }
func (*opening) HoldWithdrawal(ctx context.Context, run func(context.Context) error) error {
	return run(context.WithoutCancel(ctx))
}
func (*opening) Identity() clientport.ConnectorIdentity {
	return clientport.ConnectorIdentity{
		BuildID:           "build",
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}
}
func (*opening) Composition() clientport.ConnectorComposition {
	return clientport.ConnectorComposition{Write: true}
}
func (*opening) Ledger() repoport.ConnectorLedger      { return nil }
func (*opening) NewID() (string, error)                { return "id", nil }
func (*opening) ValidLifecycleRoot(string) bool        { return true }
func (*opening) ValidEndpoint(connector.Endpoint) bool { return true }
func (*opening) ValidOpened(connector.Opened) bool     { return true }
func (*opening) EncodeLaunch(clientport.EncodeLaunchParams) ([]byte, error) {
	return nil, nil
}
func (*opening) Guard(capabilityport.GuardParams) *capabilityport.GuardResult[*Parts[methods]] {
	return &capabilityport.GuardResult[*Parts[methods]]{
		Attachment: &Parts[methods]{},
		Revocation: revocation{},
	}
}
func (o *opening) Owner(capabilityport.OwnerParams[*Parts[methods]]) (capabilityport.ConnectorParticipant, error) {
	return o, nil
}
func (o *opening) Route(params capabilityport.RouteParams[*Parts[methods], *sessioncap.Slot[*Parts[methods]]]) error {
	slot := params.Slot

	o.slot = slot
	return nil
}
func (o *opening) Start(_ context.Context, params capabilityport.ConnectorStartParams[*Parts[methods]]) (clientport.ConnectorTransport, error) {
	binding := params.Binding

	return &endpoint{
		of:      o,
		binding: binding,
	}, nil
}
func (*opening) AttachRenewal(*Parts[methods])                {}
func (*opening) DetachRenewal(*Parts[methods])                {}
func (*opening) Renew(context.Context, *Parts[methods]) error { return nil }

type endpoint struct {
	clientport.ConnectorTransport
	of      *opening
	binding identity.Binding
}

func (e *endpoint) Endpoint() connector.Endpoint { return connector.Endpoint{Binding: e.binding} }
func (e *endpoint) Close(context.Context) error {
	e.of.ended = append(e.of.ended, "session")
	return nil
}
func (*endpoint) Retire() {}

// rooted is the root as the session calls it: what is claimed is the root's and
// the renewal is the publications'.
type rooted struct {
	*Capability[methods]
	*opening
}

// opened is a root whose session, on fakes, holds one open slot.
func opened(t *testing.T, d Deps[methods]) (*Capability[methods], *opening, connector.Opened) {
	t.Helper()
	lifetime, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var sessions *sessioncap.Capability[*Parts[methods]]
	d.Claim = func(string) error { return nil }
	d.Sessions = func() *sessioncap.Capability[*Parts[methods]] { return sessions }
	c, o := New(d), &opening{}
	var err error
	sessions, err = sessioncap.New(sessioncap.Deps[*Parts[methods]]{
		Client:      identity.ChatGPT,
		Policy:      connector.LaunchPolicy,
		Lifetime:    lifetime,
		Cancel:      cancel,
		Admission:   fake.NewAdmission(),
		Clock:       testClock{},
		Timers:      &fake.Timers{},
		Root:        rooted{c, o},
		Unavailable: func() error { return context.Canceled },
		Settings:    o,
		Gate:        o,
		Home:        o,
		IDs:         o,
		Codec:       o,
		Parts:       o,
		Journal:     c,
		Observer:    o,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := sessions.Open(context.Background(), connector.OpenCommand{
		OperationID:         "open",
		RuntimeID:           "runtime",
		ConnectorGeneration: "1",
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, o, out
}

func TestConfirmNamesTheSlotItWasAskedFor(t *testing.T) {
	c, o, out := opened(t, newFixture(t).dependencies())
	if err := c.Confirm(o.slot)(context.Background(), out.Execution); err != nil {
		t.Fatal("the slot of the request", err)
	}
	for name, other := range map[string]*sessioncap.Slot[*Parts[methods]]{
		"another slot": {},
		"no slot":      nil,
	} {
		if c.Confirm(other)(context.Background(), out.Execution) == nil {
			t.Fatal(name, "confirmed")
		}
	}
	foreign := out.Execution
	foreign.TurnID = "other"
	if c.Confirm(o.slot)(context.Background(), foreign) == nil {
		t.Fatal("another execution confirmed")
	}
}
