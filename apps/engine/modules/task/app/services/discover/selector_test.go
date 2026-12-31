package discover

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestSelectorAnswersWhatResolveAnswers(t *testing.T) {
	selector := Selector{Discover: agents(&machine{files: map[string]*program{npm: proven("a")}}, npm)}
	probed, err := selector.Select(context.Background(), codex.Expected{})
	if err != nil || probed.Path != npm || probed.SHA256 != "a" {
		t.Fatal(probed, err)
	}
	var failed *codex.Failure
	probed, err = Selector{Discover: agents(&machine{})}.Select(context.Background(), codex.Expected{})
	if !errors.As(err, &failed) || failed.Code != codex.HostNotConfigured || probed.Path != "" {
		t.Fatal(probed, err)
	}
}
