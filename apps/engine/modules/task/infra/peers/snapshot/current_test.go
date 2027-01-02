package snapshot

import (
	"context"
	"testing"

	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

func TestCurrentRefusesBeforeReadingWithoutAPublication(t *testing.T) {
	var p Client
	if got, err := p.Current(t.Context(), "host", "/scratch"); err != domain.ErrUnavailable || got != (codexclient.AuthoritySnapshot{}) {
		t.Fatal(got, err)
	}
}

type published struct{}

func (published) WithCurrent(_ context.Context, visit func(publicationpeer.Current) error) error {
	return visit(publicationpeer.Current{})
}

func TestCurrentRefusesWithoutASelection(t *testing.T) {
	named := func(string) bool { return true }
	nothing := func(publicationpeer.Current) (*codexclient.AuthoritySnapshot, error) { return nil, nil }
	for name, p := range map[string]Client{
		"no selector":      New(published{}, named, nil),
		"nothing selected": New(published{}, named, nothing),
	} {
		if got, err := p.Current(t.Context(), "host", "/scratch"); err != domain.ErrUnavailable || got != (codexclient.AuthoritySnapshot{}) {
			t.Error(name, got, err)
		}
	}
}
