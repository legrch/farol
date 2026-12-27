package operation

import (
	"bytes"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestOfflineInspect(t *testing.T) {
	record := in(operation.Retained)
	record.HasResult = true
	record.Result = operation.Result{State: operation.Completed}
	data, err := encode(record)
	if err != nil {
		t.Fatal(err)
	}
	type example struct {
		name                string
		raw                 []byte
		attempt             string
		allow, drained, bad bool
	}
	tests := []example{
		{"shared retained", data, "", true, false, false},
		{"flat retained", data, one, true, true, false},
		{"flat no exception", data, one, false, false, false},
		{"wrong attempt", data, "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a", true, false, true},
		{"invalid attempt", data, "not-a-uuid", true, false, true},
		{"empty", nil, "", false, false, true},
		{"oversized", bytes.Repeat([]byte(" "), operation.RecordBytes+1), "", false, false, true},
		{"truncated", data[:len(data)-3], "", false, false, true},
		{"future schema", []byte(strings.Replace(string(data), `"schema": 1`, `"schema": 2`, 1)), "", false, false, true},
		{"extra key", []byte(strings.Replace(string(data), `"schema": 1`, `"extra": 1, "schema": 1`, 1)), "", false, false, true},
	}
	attachment := record
	attachment.Kind = operation.Attachment
	attachmentBytes, err := encode(attachment)
	if err != nil {
		t.Fatal(err)
	}
	tests = append(tests, example{"shared attachment", attachmentBytes, "", true, false, false}, example{"flat attachment", attachmentBytes, one, true, false, true})
	for _, phase := range []operation.Phase{operation.Prepared, operation.Intended, operation.Acknowledged} {
		r := in(phase)
		raw, e := encode(r)
		if e != nil {
			t.Fatal(e)
		}
		tests = append(tests, example{string(phase), raw, one, true, phase == operation.Acknowledged, false})
	}
	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			got, err := InspectOffline(c.raw, c.attempt, c.allow)
			if got != c.drained || (err != nil) != c.bad {
				t.Fatalf("got drained=%v error=%v", got, err)
			}
		})
	}
}
