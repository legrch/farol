package container

// CPU publication metadata join only. Store, Chat and provider boundaries use
// the existing fixture; no native qualification, provider read or Task admission.
import (
	"context"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// currentCodexPublication reads both projections of the root's publication in
// one visit, as Task's peer does.
func (s *ComputerIngress) currentCodexPublication(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, *peer.TaskPublicationRead, error) {
	return taskPublication(s.published).Current(ctx, hostID, scratch)
}

func publishTaskReadMetadata(t *testing.T, p *taskPublicationFixture, source *wire.TaskCodexSource, read *wire.TaskCodexReadSelection) error {
	t.Helper()
	p.sequence++
	d, err := p.ingress.Deactivate(context.Background(), fmt.Sprintf("read-withdraw-%d", p.sequence))
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.ingress.Publish(context.Background(), fmt.Sprintf("read-publish-%d", p.sequence), wire.ComputerAuthorityPublishRequest{
		Fence: d.Fence, ExpectedStoreRevision: d.StoreRevision, SettingsRevision: fmt.Sprint(p.sequence),
		Approval: p.approval, TaskCurrentSettings: p.sourceFacts(t, source, read),
	})
	return err
}
