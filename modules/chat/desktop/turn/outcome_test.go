package turn

import (
	"context"
	"errors"
	"fmt"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestOutcomeRefusesOnlyItsOwnRefusals(t *testing.T) {
	out, err := outcome("Empty", wire.Empty{}, fmt.Errorf("wrapped: %w", refusal("chat_start_invalid")))
	if err != nil || out == nil || out.Status != "refused" || out.Code != "chat_start_invalid" || len(out.Data) != 0 {
		t.Fatal(out, err)
	}
	for _, unknown := range []error{errors.New("chat_start_unconfirmed"), context.Canceled} {
		if out, err := outcome("Empty", wire.Empty{}, unknown); out != nil || err != unknown {
			t.Fatal("unknown outcome was classified", out, err)
		}
	}
	if out, err := outcome("Empty", wire.Empty{}, nil); err != nil || out == nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
}
