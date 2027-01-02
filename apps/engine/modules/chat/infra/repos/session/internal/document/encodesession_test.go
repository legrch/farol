package document

import (
	"testing"

	"github.com/legrch/farol/tests/support/retained"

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
	for i, row := range retained.Section(t, retained.Rows(t, "record"), "tasks") {
		entry := DecodeTaskBinding(retained.Parsed(t, row["value"]), retained.Text(row["session"]))
		want := codec.Object{{
			Name:  "readable",
			Value: entry.Readable,
		}, {
			Name:  "key",
			Value: entry.Key,
		}}
		if entry.Readable {
			want[1] = codec.Member{
				Name:  "binding",
				Value: entry.Binding.Value(),
			}
		}
		if got := string(session.Encode(want)); got != retained.Text(row["entry"]) {
			t.Errorf("%d: %s want %s", i, got, row["entry"])
		}
	}
}
