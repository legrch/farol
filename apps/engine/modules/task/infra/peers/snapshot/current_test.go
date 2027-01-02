package snapshot

import (
	"context"
	"testing"

	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

func TestCurrentRefusesBeforeReadingWithoutAPublication(t *testing.T) {
	var p Client
	if got, err := p.Current(t.Context(), "host", "/scratch"); err != domain.ErrUnavailable || got != (selectionclient.AuthoritySnapshot{}) {
		t.Fatal(got, err)
	}
}

type published struct{}

func (published) WithCurrent(_ context.Context, visit func(publicationpeer.Current) error) error {
	return visit(publicationpeer.Current{})
}
