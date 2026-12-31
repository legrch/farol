package container

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

// Composition refuses a missing concrete owner with the one unavailable
// refusal, never with another owner's failure.
func TestComputerCompositionRefusesMissingOwnersExactly(t *testing.T) {
	store := &accessrepo.Store{}
	peer := wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
	service, doubles := &chatlifecycle.Service{}, &workspacefixture.Workspace{}
	routes := map[string]func() (bool, error){}
	for name, compose := range map[string]struct {
		store         *accessrepo.Store
		chat          *chatlifecycle.Service
		native        computerstore.Files
		owner, device string
		peer          wire.Context
	}{
		"ingress chat":     {store, nil, doubles, "owner", "computer", peer},
		"ingress store":    {nil, service, doubles, "owner", "computer", peer},
		"ingress native":   {store, service, nil, "owner", "computer", peer},
		"ingress owner":    {store, service, doubles, "", "computer", peer},
		"ingress computer": {store, service, doubles, "owner", "", peer},
		"ingress peer":     {store, service, doubles, "owner", "computer", wire.Context{ProfileId: "profile"}},
	} {
		routes[name] = func() (bool, error) {
			out, err := newComputerIngress(compose.store, compose.chat, compose.native, compose.peer, compose.owner, compose.device)
			return out != nil, err
		}
	}
	for name, compose := range routes {
		if composed, err := compose(); composed || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Error(name, composed, err)
		}
	}
	ingress, err := newComputerIngress(store, service, doubles, peer, "owner", "computer")
	if err != nil || ingress == nil {
		t.Fatal("complete owners refused", err)
	}
	if clock := ingress.held.Clock(); clock != (accessrepo.Clock{}) {
		t.Fatalf("a root without a clock reads %T", clock)
	}
}

// currentCodexPublication reads both projections of the root's publication in
// one visit, as Task's peer does.
func (s *ComputerIngress) currentCodexPublication(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, *publication.Read, error) {
	return taskPublication(s.published).Current(ctx, hostID, scratch)
}

func publishTaskReadMetadata(t *testing.T, p *taskPublicationFixture, source *sourcect.CodexSource, read *sourcect.ReadReference) error {
	t.Helper()
	p.sequence++
	d, err := p.ingress.Deactivate(context.Background(), fmt.Sprintf("read-withdraw-%d", p.sequence))
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.ingress.Publish(context.Background(), fmt.Sprintf("read-publish-%d", p.sequence), publishing{withdrawn: *d, SettingsRevision: fmt.Sprint(p.sequence),
		Approval: p.approval, Facts: p.sourceFacts(t, source, read),
	})
	return err
}
