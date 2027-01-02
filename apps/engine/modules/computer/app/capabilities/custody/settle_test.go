package custody

import (
	"context"
	"errors"
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// settlement is both answers of Settle.
type settlement struct {
	capabilityport.KeyAnswer
	Stored *bool
}

func TestSettleRecordsWhatTheKeyFileHolds(t *testing.T) {
	ctx := context.Background()
	s, f := composed(t)
	settled := func() settlement {
		answer, stored := s.Settle(ctx)
		return settlement{answer, stored}
	}
	// Agreeing settings are not written.
	if out := settled(); out.Status != connector.RecordDone || out.Stored == nil || !*out.Stored || slices.Contains(f.calls, "credential") {
		t.Fatal(out.Status, out.Code, f.calls)
	}
	f.stored = false
	if out := settled(); out.Status != connector.RecordDone || out.Stored == nil || *out.Stored || f.document.Text("connectors.secureMcp.credential") != "missing" {
		t.Fatal(out.Status, out.Code, f.calls)
	}
	f.stored = true
	f.answers = map[string]connector.RecordStatus{"credential": connector.RecordUnknown}
	if out := settled(); out.Status != connector.RecordUnknown {
		t.Fatal(out.Status, out.Code)
	}
	// Each look removes the copies of a store that died; one that stays changes
	// no answer.
	f.answers, f.sweepErr = nil, errors.New("busy")
	if out := settled(); out.Status != connector.RecordDone || out.Stored == nil || !*out.Stored || f.swept != 4 {
		t.Fatal(out.Status, out.Code, f.swept)
	}
}

func TestSettleRecordsNothingOfAnUnreadableKeyFileOrDocument(t *testing.T) {
	ctx := context.Background()
	s, f := composed(t)
	f.statusErr = errors.New("unsafe")
	answer, stored := s.Settle(ctx)
	out := settlement{answer, stored}
	// An unreadable key file is not a missing key: nothing is said of one.
	if out.Status != connector.RecordRefused || out.Code != codeStore || out.Stored != nil || len(f.calls) != 0 {
		t.Fatal(out.Status, out.Code, f.calls)
	}
	s, f = composed(t)
	f.document = nil
	answer, stored = s.Settle(ctx)
	out = settlement{answer, stored}
	if out.Status != connector.RecordRefused || out.Code != codeUnavailable || len(f.calls) != 0 {
		t.Fatal(out.Status, out.Code, f.calls)
	}
}
