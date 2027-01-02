package retirement

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestRetirementAcknowledgesOnlyItsOwnPublication(t *testing.T) {
	m := &recordingPublisher{}
	cells := &retirementCells{}
	r := cells.retirement(t, m)
	exact := AcknowledgeRetirementCommand{
		HandoffID:     "handoff-1",
		ReceiptDigest: hex.EncodeToString(append([]byte{7}, make([]byte, 31)...)),
	}
	if out, err := r.AcknowledgeRetirement(context.Background(), exact); out != nil || err != domain.ErrHandoffRefused {
		t.Fatal("ACK before prepare", out, err)
	}
	if _, err := r.PrepareRetirement(context.Background(), PrepareRetirementCommand{HandoffID: "handoff-1"}); err != nil {
		t.Fatal(err)
	}
	for name, cmd := range map[string]AcknowledgeRetirementCommand{
		"crossed-handoff": {HandoffID: "handoff-2", ReceiptDigest: exact.ReceiptDigest},
		"crossed-digest":  {HandoffID: "handoff-1", ReceiptDigest: strings.Repeat("ab", 32)},
		"zero-digest":     {HandoffID: "handoff-1", ReceiptDigest: strings.Repeat("0", 64)},
		"short-digest":    {HandoffID: "handoff-1", ReceiptDigest: "07"},
	} {
		if out, err := r.AcknowledgeRetirement(context.Background(), cmd); out != nil || err != domain.ErrHandoffRefused {
			t.Fatal(name, out, err)
		}
	}
	if cells.releases != 0 || m.calls != 1 {
		t.Fatal("a refused ACK acted", cells.releases, m.calls)
	}
	cells.release = errors.New("reader close unknown")
	if out, err := r.AcknowledgeRetirement(context.Background(), exact); out != nil || err != cells.release || m.calls != 1 {
		t.Fatal("ACK over an unreleased reader", out, err, m.calls)
	}
	cells.release = nil
	out, err := r.AcknowledgeRetirement(context.Background(), exact)
	if err != nil || out.Digest != ackDigest || len(m.acknowledged) != 1 || m.acknowledged[0].Publication.HandoffID != "handoff-1" || m.acknowledged[0].Publication.ReceiptDigest != [32]byte{7} || m.calls != 2 || cells.gate.inside {
		t.Fatal("ACK", out, err, m.calls)
	}
	if out, err = r.AcknowledgeRetirement(context.Background(), exact); out != nil || err != domain.ErrHandoffRefused || m.calls != 2 {
		t.Fatal("ACK replay", out, err, m.calls)
	}
}
