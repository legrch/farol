package snapshot

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

func TestCurrentRefusesBeforeReadingWithoutAPublication(t *testing.T) {
	var p Client
	if got, err := p.Current(t.Context(), "host", "/scratch"); err != domain.ErrUnavailable || got != (codex.AuthoritySnapshot{}) {
		t.Fatal(got, err)
	}
}
