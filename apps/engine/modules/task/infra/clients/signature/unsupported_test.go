//go:build !darwin

package signature

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestAPlatformWithoutTheToolProvesNothing(t *testing.T) {
	got := New().Inspect(context.Background(), "/c")
	if got != (codex.Inspection{Unsupported: true}) || codex.Classify(got) == codex.SignedByOpenAI {
		t.Fatal(got)
	}
}
