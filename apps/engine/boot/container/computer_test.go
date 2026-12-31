package container

import (
	"context"
	"fmt"
	"testing"

	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
)

func publishTaskReadMetadata(t *testing.T, p *taskPublicationFixture, source *sourcect.CodexSource) error {
	t.Helper()
	p.sequence++
	d, err := p.ingress.Deactivate(context.Background(), fmt.Sprintf("read-withdraw-%d", p.sequence))
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.ingress.Publish(context.Background(), fmt.Sprintf("read-publish-%d", p.sequence), publishing{withdrawn: *d, SettingsRevision: fmt.Sprint(p.sequence),
		Approval: p.approval, Facts: p.sourceFacts(t, source),
	})
	return err
}
