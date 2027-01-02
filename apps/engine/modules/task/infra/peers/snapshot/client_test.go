package snapshot

import (
	"testing"

	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

func TestCurrentRefusesWithoutASelection(t *testing.T) {
	named := func(string) bool {
		return true
	}
	nothing := func(publicationpeer.Current) (*selectionclient.AuthoritySnapshot, error) {
		return nil, nil
	}
	for name, p := range map[string]Client{
		"no selector":      New(published{}, named, nil),
		"nothing selected": New(published{}, named, nothing),
	} {
		if got, err := p.Current(t.Context(), "host", "/scratch"); err != domain.ErrUnavailable || got != (selectionclient.AuthoritySnapshot{}) {
			t.Error(name, got, err)
		}
	}
}
