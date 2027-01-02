package selection

import (
	"context"
	"errors"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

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
