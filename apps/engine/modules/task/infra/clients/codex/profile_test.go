package codex

// Controlled pipe evidence only: no provider, process or native boundary.
import (
	"context"
	"errors"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/infra/child"
)

type foreignSelection struct{ clientport.ProfileSelection }

func TestProfileSelectionKeepsTheExactSealedPair(t *testing.T) {
	s := testSelection()
	sealed := ProfileSelection{Selection: s}
	if sealed.Binding() != s.Binding || sealed.Follows() || SelectedProfile(sealed) != sealed {
		t.Fatal(sealed)
	}
	sealed.Followup = authorityFollowup(s)
	if !sealed.Follows() || SelectedProfile(sealed) != sealed {
		t.Fatal(sealed)
	}
	if SelectedProfile(foreignSelection{sealed}) != (ProfileSelection{}) {
		t.Fatal("foreign selection was adopted")
	}
}

func TestProfileClientsHandOutTheOriginalClientOrNone(t *testing.T) {
	original, _ := newFixture(t)
	s := testSelection()
	sealed := ProfileSelection{Selection: s, Followup: authorityFollowup(s), Interrupt: authorityInterrupt(s)}
	uncertain := errors.New("construction uncertain")
	for name, c := range map[string]struct {
		client *Client
		err    error
	}{"client": {original, nil}, "client-with-error": {original, uncertain}, "refused": {nil, uncertain}, "absent": {nil, nil}} {
		clients := &ProfileClients{New: func(got ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*Client, error) {
			if got != sealed || grant == nil || dispatch == nil {
				t.Fatal(name, "sealed selection or grants replaced")
			}
			return c.client, c.err
		}}
		handle, err := clients.Open(sealed, func(context.Context, task.Binding) error { return nil }, fixtureDispatchCheck)
		if original, _ := handle.(*Client); err != c.err || (handle == nil) != (c.client == nil) || original != c.client {
			t.Fatal(name, handle, err)
		}
	}
	// The native constructor refuses an invalid selection before any effect.
	if handle, err := NewNative().Clients.Open(ProfileSelection{}, nil, nil); handle != nil || !errors.Is(err, task.ErrInvalid) {
		t.Fatal(handle, err)
	}
}

// The native constructor is inert, so what it was given can be read back without
// a host.
func TestNativeClientsCarryOnlyTheGrantedInterrupt(t *testing.T) {
	s := testSelection()
	allow := func(context.Context, task.Binding) error { return nil }
	for name, q := range map[string]InterruptQualification{"granted": authorityInterrupt(s), "absent": {}} {
		sealed := ProfileSelection{Selection: s, Interrupt: q}
		if sealed.Interrupts() != (name == "granted") {
			t.Fatal(name, "stop reported without its grant")
		}
		handle, err := NewNative().Clients.Open(sealed, allow, fixtureDispatchCheck)
		if err != nil || handle.(*Client).interrupt != q {
			t.Fatal(name, "native client lost or invented the grant", err)
		}
		if err := handle.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	crossed := authorityInterrupt(s)
	crossed.Selection.SocketPath = "/other/socket"
	if handle, err := NewNative().Clients.Open(ProfileSelection{Selection: s, Interrupt: crossed}, allow, fixtureDispatchCheck); handle != nil || !errors.Is(err, task.ErrInvalid) {
		t.Fatal("unbound grant built a client", err)
	}
}

// Production composes a lifetime from a publication, which has no field that
// grants stop. Whoever adds one changes this test on purpose.
func TestPublishedCompositionOffersNoStop(t *testing.T) {
	x := authoritySnapshot().Selection
	published := Published(&publication.Publication{Binding: x.Binding, ExecutablePath: x.ExecutablePath, ExecutableSHA256: x.ExecutableSHA256,
		SocketPath: x.SocketPath, ExpectedCodexHome: x.ExpectedCodexHome, Protocol: x.Protocol, SchemaSHA256: x.SchemaSHA256,
		Sandbox: x.Sandbox, ApprovalPolicy: x.ApprovalPolicy, GrantedAt: x.GrantedAt, ExpiresAt: x.ExpiresAt,
		HostGeneration: 1, ComputerGeneration: 1, GrantHostGeneration: 1, GrantComputerGeneration: 1, Access: "write",
		VerifiedWorkspaceID: x.Binding.WorkspaceID, VerifiedComputerGeneration: 1,
		Followup: &publication.Followup{Kind: FollowupSchemaKind, Protocol: x.Protocol, BaseSchemaSHA256: x.SchemaSHA256, SchemaSHA256: authorityFollowup(x).Witness.SchemaSHA256}})
	snapshot := published.WithRoute(x.Binding.HostID, x.ScratchRoot).WithScratchIdentity(7, 4)
	if err := snapshot.check(); err != nil {
		t.Fatal("publication is not one a lifetime accepts", err)
	}
	selection, _ := ProfileCurrent(SelectionAuthorityOptions{Selected: snapshot})
	if !SelectedProfile(selection).Follows() || SelectedProfile(selection).Interrupts() {
		t.Fatal("published selection offers stop", selection)
	}
	handle, err := NewNative().Clients.Open(selection, func(context.Context, task.Binding) error { return nil }, fixtureDispatchCheck)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close(context.Background())
	client := handle.(*Client)
	r, err := client.Cancel(context.Background(), cancelDispatch(client.selection, "published-stop"), func(task.Reference) error { return nil })
	if !errors.Is(err, task.ErrUnsupported) || r.Code != "TASK_CONTROL_NOT_QUALIFIED" || client.interrupt != (InterruptQualification{}) {
		t.Fatal("production composition offers stop", r, err)
	}
}

func TestProfileAuthorityIsBuiltOnlyWhenAsked(t *testing.T) {
	refused := ProfileAuthority(SelectionAuthorityOptions{})
	if a, err := refused(); a != nil || !errors.Is(err, task.ErrInvalid) {
		t.Fatal("refusal returned a handle", a, err)
	}
	snapshot := authoritySnapshot()
	accepted := ProfileAuthority(SelectionAuthorityOptions{Selected: snapshot, ReadCurrent: func(context.Context) (AuthoritySnapshot, error) { return snapshot, nil },
		Verifier: authorityVerifier(func(context.Context, Selection) error { return nil }), Now: func() time.Time { return snapshot.Selection.GrantedAt.Add(time.Minute) }})
	a, err := accepted()
	if err != nil || a == nil {
		t.Fatal(a, err)
	}
	if b, err := a.Resolve(context.Background(), authorityRequest(snapshot)); err != nil || b != snapshot.Selection.Binding {
		t.Fatal(b, err)
	}
}

func TestProfileCurrentNamesTheGrantOfItsAuthority(t *testing.T) {
	snapshot := authoritySnapshot()
	snapshot.Interrupt = authorityInterrupt(snapshot.Selection)
	selection, authority := ProfileCurrent(SelectionAuthorityOptions{Selected: snapshot, ReadCurrent: func(context.Context) (AuthoritySnapshot, error) { return snapshot, nil },
		Verifier: authorityVerifier(func(context.Context, Selection) error { return nil }), Now: func() time.Time { return snapshot.Selection.GrantedAt.Add(time.Minute) }})
	if selection != clientport.ProfileSelection(ProfileSelection{Selection: snapshot.Selection, Followup: snapshot.Followup, Interrupt: snapshot.Interrupt}) {
		t.Fatal(selection)
	}
	if a, err := authority(); err != nil || a == nil {
		t.Fatal(a, err)
	}
}

type profileTestStoppable struct{ *Client }

func (profileTestStoppable) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{Create: true, Continue: true, Message: true, Cancel: true}, nil
}

func TestChatCodexOffersNoStop(t *testing.T) {
	stoppable := profileTestStoppable{&Client{}}
	got, err := ForChat(stoppable).Supports(context.Background(), task.Binding{})
	if err != nil || got != (task.Capabilities{Create: true, Continue: true, Message: true}) {
		t.Fatal(got, err)
	}
	if !child.Missing(ForChat(nil)) || !child.Missing(ForChat((*Client)(nil))) {
		t.Fatal("an absent provider was wrapped into a present one")
	}
}

// Each sealed authority keeps what its own verifier saw.
func TestNativeMakesAVerifierForEveryAuthority(t *testing.T) {
	native := NewNative()
	first, second := native.Verifier(), native.Verifier()
	if first == nil || second == nil || first == second {
		t.Fatal("verifiers are shared", first, second)
	}
}
