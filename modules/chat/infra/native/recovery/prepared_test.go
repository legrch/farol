//go:build !darwin

package recovery

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

func TestPreparedEvidenceIsRefusedOffDarwin(t *testing.T) {
	if _, err := pending(store.PreparedEmptyInput{}); err != handoff.Refused {
		t.Fatal(err)
	}
	if files, err := archived(context.Background(), store.PreparedEmptyInput{}, nil); files != nil || err != handoff.Refused {
		t.Fatal(files, err)
	}
}
