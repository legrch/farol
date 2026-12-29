package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func roundTripSession(v any, b session.Binding) ([]byte, error) {
	s, err := DecodeSession(v, b)
	if err != nil {
		return nil, err
	}
	return EncodeSession(s)
}

func TestTaskBindingRows(t *testing.T) {
	for i, row := range section(t, rows(t, "record"), "tasks") {
		entry := DecodeTaskBinding(parsed(t, row["value"]), str(row["session"]))
		want := codec.Object{{Name: "readable", Value: entry.Readable}, {Name: "key", Value: entry.Key}}
		if entry.Readable {
			want[1] = codec.Member{Name: "binding", Value: entry.Binding.Value()}
		}
		if got := string(session.Encode(want)); got != str(row["entry"]) {
			t.Errorf("%d: %s want %s", i, got, row["entry"])
		}
	}
}

func looseSession(value any) session.Session {
	f := members(value)
	o := members(f["operation"])
	return session.Session{
		Binding: looseBinding(f["binding"]), Epoch: number(f["epoch"]), Phase: session.Phase(str(f["phase"])),
		Operation: &session.Operation{
			Request:     session.Request{OperationID: str(o["operationId"]), Source: session.Source(str(o["source"])), SourceBoundary: str(o["sourceBoundary"])},
			SourceEpoch: number(o["sourceEpoch"]), SummaryDispatch: session.Dispatch(str(o["summaryDispatch"])),
		},
		BlockedCode: optional(f["blockedCode"]),
	}
}
