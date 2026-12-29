package custody

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestSettleRecordsWhatTheKeyFileHolds(t *testing.T) {
	ctx := context.Background()
	s, f := service(t)
	settled := func() *SettleResult {
		t.Helper()
		result, err := s.Settle(ctx, SettleCommand{})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	// Agreeing settings are not written.
	if out := settled(); out.Status != Done || out.Stored == nil || !*out.Stored || slices.Contains(f.calls, "credential") {
		t.Fatal(out.Status, out.Code, f.calls)
	}
	f.stored = false
	if out := settled(); out.Status != Done || out.Stored == nil || *out.Stored || f.document.Text("connectors.secureMcp.credential") != "missing" {
		t.Fatal(out.Status, out.Code, f.calls)
	}
	f.stored = true
	f.answers = map[string]connector.RecordStatus{"credential": Unknown}
	if out := settled(); out.Status != Unknown {
		t.Fatal(out.Status, out.Code)
	}
	// Each look removes the copies of a store that died; one that stays changes
	// no answer.
	f.answers, f.sweepErr = nil, errors.New("busy")
	if out := settled(); out.Status != Done || out.Stored == nil || !*out.Stored || f.swept != 4 {
		t.Fatal(out.Status, out.Code, f.swept)
	}
}

func TestSettleRecordsNothingOfAnUnreadableKeyFileOrDocument(t *testing.T) {
	ctx := context.Background()
	s, f := service(t)
	f.statusErr = errors.New("unsafe")
	out, err := s.Settle(ctx, SettleCommand{})
	// An unreadable key file is not a missing key: nothing is said of one.
	if err != nil || out.Status != Refused || out.Code != codeStore || out.Stored != nil || len(f.calls) != 0 {
		t.Fatal(out.Status, out.Code, f.calls, err)
	}
	s, f = service(t)
	f.document = nil
	out, err = s.Settle(ctx, SettleCommand{})
	if err != nil || out.Status != Refused || out.Code != codeUnavailable || len(f.calls) != 0 {
		t.Fatal(out.Status, out.Code, f.calls, err)
	}
}
