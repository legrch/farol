package records

import (
	"bytes"
	"strings"
	"testing"
)

func TestBoundsEncodingAndPrivateErrors(t *testing.T) {
	for _, data := range [][]byte{
		[]byte(`{"private fixture":"value"}`),
		[]byte(`{"schema":true}`),
		[]byte(`null`),
		[]byte(`[]`),
		[]byte(`{} {}`),
		[]byte(`{"v":"\ud800"}`),
		[]byte(`{"v":"\udc00"}`),
		[]byte(`{"v":"\ud800\u0041"}`),
		[]byte{'{', '"', 'x', '"', ':', '"', 0xff, '"', '}'},
	} {
		_, err := DecodeRetained(data)
		if err == nil || (err != Invalid && err != EncodingInvalid) || strings.Contains(err.Error(), "private") {
			t.Fatalf("invalid/private boundary leaked: %v", err)
		}
	}
	if _, err := DecodeRetained(bytes.Repeat([]byte{' '}, MaxRecordBytes+1)); err != Oversized {
		t.Fatalf("unchecked record bound: %v", err)
	}
	op := acceptedOperation()
	j := Journal{Schema: "farol.installed-update-journal/1", Operation: op, Phase: "prepared"}
	data, _ := EncodeJournal(j)
	data = append(data, bytes.Repeat([]byte{' '}, MaxRecordBytes-len(data))...)
	if _, err := DecodeJournal(data, op); err != nil {
		t.Fatalf("exact read bound refused: %v", err)
	}
	j.Source.Version = strings.Repeat("a", MaxHelperRecordBytes)
	if _, err := EncodeJournal(j); err != Oversized {
		t.Fatalf("helper writer bound missed: %v", err)
	}
	// Preserve valid paired Unicode exactly, including a literal escaped backslash.
	if m, err := decode([]byte(`{"v":"\ud83d\ude00","literal":"\\ud800"}`)); err != nil || m["v"] != "😀" || m["literal"] != `\ud800` {
		t.Fatalf("valid Unicode changed: %v, %v", m, err)
	}
	if _, ok := text(strings.Repeat("😀", 64), 0, 128); !ok {
		t.Fatal("UTF-16 max boundary refused")
	}
	if _, ok := text(strings.Repeat("😀", 65), 0, 128); ok {
		t.Fatal("TS persisted string bound widened")
	}
}
