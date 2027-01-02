package task_test

import (
	"context"
	"testing"

	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
)

// A publication whose Store status cannot confirm the write is unknown under
// its own code and poisons the root.
func TestPublicationWithoutConfirmedStoreStateIsUnknown(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.ingress.store = unconfirmedPublicationStore{p.store}
	out, err := p.publishOnce(t, "unconfirmed", nil)
	if out != nil || err == nil || err.Error() != "COMPUTER_PUBLICATION_UNKNOWN" || p.store.updates != 1 || !p.ingress.rootState().Unknown() {
		t.Fatal(out, err, p.store.updates)
	}
}

type unconfirmedPublicationStore struct {
	*taskPublicationStore
}

func (s unconfirmedPublicationStore) Status(ctx context.Context) (accessrepo.Status, error) {
	status, err := s.taskPublicationStore.Status(ctx)
	if s.updates > 0 {
		status.Revision++
	}
	return status, err
}
