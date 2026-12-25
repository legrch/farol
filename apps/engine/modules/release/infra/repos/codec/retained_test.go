package codec

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOpaqueManifestAndLosslessInode(t *testing.T) {
	raw := []byte(`{"schema":"farol.ready-update/1","handle":"fixture","manifest": { "unknown": [1, null] },"operation":null}`)
	r, err := DecodeRetained(raw)
	if err != nil || string(r.Manifest) != `{ "unknown": [1, null] }` || r.Operation != nil {
		t.Fatalf("opaque manifest changed: %+v, %v", r, err)
	}
	for i := range raw {
		raw[i] = 'x'
	}
	if string(r.Manifest) != `{ "unknown": [1, null] }` {
		t.Fatal("manifest aliased caller buffer")
	}
	v := map[string]any{"schema": "farol.rejected-update-target/1", "operationId": acceptedOperation().ID, "source": acceptedOperation().Source, "target": acceptedOperation().Target, "directoryIdentity": map[string]string{"device": "18446744073709551615", "inode": "123456789012345678901234567890"}}
	data, _ := json.Marshal(v)
	witness, err := DecodeRejectedTarget(data, acceptedOperation())
	if err != nil || witness.Inode != "123456789012345678901234567890" || witness.Device != "18446744073709551615" {
		t.Fatalf("native identity was numerically coerced: %+v, %v", witness, err)
	}
}

// The limit is the desktop's: at most 4096 code points, empty allowed, a string
// or nothing.
func TestNotesKeepTheirTextAndLimit(t *testing.T) {
	record := func(notes string) []byte {
		return []byte(`{"schema":"farol.ready-update/1","handle":"fixture","manifest":{},"notes":` + notes + `,"operation":null}`)
	}
	receipt := func(notes string) []byte {
		return []byte(strings.Replace(string(record(notes)), `"operation":null`, `"operation":null,"observedAt":"","phase":"completed","runningBuildId":"`+strings.Repeat("a", 64)+`"`, 1))
	}
	for _, want := range []string{"", "one\ntwo\t<b> \u2028 \"q\"", strings.Repeat("\u044f", 4096), strings.Repeat("\U0001f600", 4096)} {
		notes, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		r, err := DecodeRetained(record(string(notes)))
		if err != nil || r.Notes == nil || *r.Notes != want {
			t.Fatalf("notes of %d bytes changed: %v", len(want), err)
		}
		saved, err := DecodeReceipt(receipt(string(notes)))
		if err != nil || saved.Notes == nil || *saved.Notes != want {
			t.Fatalf("notes of %d bytes changed in the receipt: %v", len(want), err)
		}
	}
	for _, notes := range []string{"null", "1", "[]", `"` + strings.Repeat("a", 4097) + `"`, `"` + strings.Repeat("\u044f", 4097) + `"`, `"` + strings.Repeat("\U0001f600", 4096) + `a"`} {
		if r, err := DecodeRetained(record(notes)); r != nil || err != Invalid {
			t.Fatalf("notes admitted: %.20s, %v", notes, err)
		}
		if r, err := DecodeReceipt(receipt(notes)); r != nil || err != Invalid {
			t.Fatalf("notes admitted in the receipt: %.20s, %v", notes, err)
		}
	}
}
