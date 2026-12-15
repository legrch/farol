//go:build !darwin

package recovery

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

func TestPreparedEvidenceIsRefusedOffDarwin(t *testing.T) {
	if _, err := pending(port.PreparedEmptyInput{}); err != handoff.Refused {
		t.Fatal(err)
	}
	if files, err := archived(context.Background(), port.PreparedEmptyInput{}); files != nil || err != handoff.Refused {
		t.Fatal(files, err)
	}
}
