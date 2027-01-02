package codex

// Controlled pipe evidence only: no provider, process or native boundary.
import (
	"context"
	"errors"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Production composes a lifetime from a publication, which has no field that
// grants stop. Whoever adds one changes this test on purpose.
func TestPublishedCompositionOffersNoStop(t *testing.T) {
	x := authoritySnapshot().Selection
	published := Published(&publication.Publication{
		Binding:                    x.Binding,
		ExecutablePath:             x.ExecutablePath,
		ExecutableSHA256:           x.ExecutableSHA256,
		SocketPath:                 x.SocketPath,
		ExpectedCodexHome:          x.ExpectedCodexHome,
		Protocol:                   x.Protocol,
		SchemaSHA256:               x.SchemaSHA256,
		Sandbox:                    x.Sandbox,
		ApprovalPolicy:             x.ApprovalPolicy,
		GrantedAt:                  x.GrantedAt,
		ExpiresAt:                  x.ExpiresAt,
		HostGeneration:             1,
		ComputerGeneration:         1,
		GrantHostGeneration:        1,
		GrantComputerGeneration:    1,
		Access:                     "write",
		VerifiedWorkspaceID:        x.Binding.WorkspaceID,
		VerifiedComputerGeneration: 1,
		Followup: &publication.Control{
			Kind:             FollowupSchemaKind,
			Protocol:         x.Protocol,
			BaseSchemaSHA256: x.SchemaSHA256,
			SchemaSHA256:     authorityFollowup(x).Witness.SchemaSHA256,
		},
	})
	snapshot := published.WithRoute(x.Binding.HostID, x.ScratchRoot).WithScratchIdentity(7, 4)
	if err := snapshot.check(); err != nil {
		t.Fatal("publication is not one a lifetime accepts", err)
	}
	selection, _ := ProfileCurrent(SelectionAuthorityOptions{Selected: snapshot})
	if SelectedProfile(selection).Followup == (FollowupQualification{}) || SelectedProfile(selection).Interrupt != (InterruptQualification{}) {
		t.Fatal("published selection offers stop", selection)
	}
	handle, err := NewNative().Clients.Open(clientport.OpenParams{
		Selection: selection,
		Grant:     func(context.Context, task.Binding) error { return nil },
		Dispatch:  fixtureDispatchCheck,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close(context.Background())
	c := handle.(*Client)
	r, err := c.Cancel(context.Background(), cancelDispatch(c.selection, "published-stop"), func(task.Reference) error { return nil })
	if !errors.Is(err, domain.ErrUnsupported) || r.Code != "TASK_CONTROL_NOT_QUALIFIED" || c.interrupt != (InterruptQualification{}) {
		t.Fatal("production composition offers stop", r, err)
	}
}

func TestProfileAuthorityIsBuiltOnlyWhenAsked(t *testing.T) {
	refused := ProfileAuthority(SelectionAuthorityOptions{})
	if a, err := refused(); a != nil || !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("refusal returned a handle", a, err)
	}
	snapshot := authoritySnapshot()
	accepted := ProfileAuthority(SelectionAuthorityOptions{
		Selected:    snapshot,
		ReadCurrent: func(context.Context) (AuthoritySnapshot, error) { return snapshot, nil },
		Verifier:    authorityVerifier(func(context.Context, Selection) error { return nil }),
		Now:         func() time.Time { return snapshot.Selection.GrantedAt.Add(time.Minute) },
	})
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
	selection, authority := ProfileCurrent(SelectionAuthorityOptions{
		Selected:    snapshot,
		ReadCurrent: func(context.Context) (AuthoritySnapshot, error) { return snapshot, nil },
		Verifier:    authorityVerifier(func(context.Context, Selection) error { return nil }),
		Now:         func() time.Time { return snapshot.Selection.GrantedAt.Add(time.Minute) },
	})
	if selection != clientport.ProfileSelection(ProfileSelection{
		Selection: snapshot.Selection,
		Followup:  snapshot.Followup,
		Interrupt: snapshot.Interrupt,
	}) {
		t.Fatal(selection)
	}
	if a, err := authority(); err != nil || a == nil {
		t.Fatal(a, err)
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

func TestTheProfileOfAnAccountIsBelowItsHome(t *testing.T) {
	if got := Home("/users/owner"); got != "/users/owner/.codex" {
		t.Fatal(got)
	}
}

// The name is that of the folder that earlier runs left in the state directory.
func TestTheAgentsWorkBelowTheStateDirectory(t *testing.T) {
	if got := WorkFolder("/state"); got != "/state/codex-agent" {
		t.Fatal(got)
	}
}
