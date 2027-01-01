package snapshot

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

func TestCurrentRefusesBeforeReadingWithoutAPublication(t *testing.T) {
	var p Client
	if got, err := p.Current(t.Context(), "host", "/scratch"); err != domain.ErrUnavailable || got != (codex.AuthoritySnapshot{}) {
		t.Fatal(got, err)
	}
}

type published struct{}

func (published) WithCurrent(_ context.Context, visit func(publication.Current) error) error {
	return visit(publication.Current{})
}

func TestCurrentRefusesWithoutASelection(t *testing.T) {
	named := func(string) bool { return true }
	nothing := func(publication.Current) (*codex.AuthoritySnapshot, error) { return nil, nil }
	for name, p := range map[string]Client{"no selector": New(published{}, named, nil), "nothing selected": New(published{}, named, nothing)} {
		if got, err := p.Current(t.Context(), "host", "/scratch"); err != domain.ErrUnavailable || got != (codex.AuthoritySnapshot{}) {
			t.Error(name, got, err)
		}
	}
}
