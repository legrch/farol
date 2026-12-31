package access_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestDiscloseAsksThePublicationTheFolderAndTheCaller(t *testing.T) {
	e := handofffixture.Start(t)
	ctx := context.Background()
	grant, err := e.Access.Enter(ctx, e.Party(handofffixture.Allowed))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Access.Disclose(ctx, e.Party(handofffixture.Allowed), grant); err != nil {
		t.Fatal(err)
	}
	e.Recheck = domain.ErrIdentity
	if err := e.Access.Disclose(ctx, e.Party(handofffixture.Allowed), grant); err != domain.ErrIdentity {
		t.Fatal("disclosed after the publication went", err)
	}
	e.Recheck = nil
	lost := e.Party(handofffixture.Allowed)
	lost.Project = func(context.Context, publication.AgentProject) (bool, error) { return false, nil }
	if err := e.Access.Disclose(ctx, lost, grant); err != domain.ErrUnavailable {
		t.Fatal("disclosed without the folder that was controlled", err)
	}
	gone := func(context.Context) error { return domain.ErrState }
	if err := e.Access.Disclose(ctx, e.Party(gone), grant); !errors.Is(err, domain.ErrState) {
		t.Fatal(err)
	}
}
