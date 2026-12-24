package custody

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func (f *fake) Reference() (string, error) {
	if f.statusErr != nil {
		return "", f.statusErr
	}
	return "file:/keys/control-plane-api-key", nil
}

func TestReferenceNamesTheSavedKeyAlone(t *testing.T) {
	ctx := context.Background()
	s, f := service(t)
	f.stored = false
	absent, err := s.Reference(ctx, ReferenceQuery{})
	if err != nil || absent.Stored || absent.Reference != "" {
		t.Fatalf("%+v %v", absent, err)
	}
	f.stored, f.sweepErr = true, errors.New("busy")
	named, err := s.Reference(ctx, ReferenceQuery{})
	if err != nil || !named.Stored || named.Reference != "file:/keys/control-plane-api-key" {
		t.Fatalf("%+v %v", named, err)
	}
	f.statusErr = errors.New("unsafe")
	refused, err := s.Reference(ctx, ReferenceQuery{})
	if !errors.Is(err, f.statusErr) || refused.Stored {
		t.Fatalf("%+v %v", refused, err)
	}
	if f.swept != 3 {
		t.Fatal("the copies of a store that died were looked for", f.swept)
	}
}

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
	f.answers = map[string]capability.RecordStatus{"credential": Unknown}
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
