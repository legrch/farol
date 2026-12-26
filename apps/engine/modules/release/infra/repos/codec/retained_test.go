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

// These are codec fixtures, not native filesystem identity evidence.
func TestStagedIdentityRetainedBoundary(t *testing.T) {
	op := map[string]any{"operationId": strings.Repeat("e", 32), "source": map[string]any{"digest": strings.Repeat("a", 64), "version": "0.1.8-owner.beta.1", "buildId": strings.Repeat("b", 64)}, "target": map[string]any{"digest": strings.Repeat("c", 64), "version": "0.1.9-owner.beta.1", "buildId": strings.Repeat("d", 64)}}
	identity := func(dev, ino, birth any) map[string]any {
		return map[string]any{"dev": dev, "ino": ino, "birthtimeNs": birth}
	}
	record := func(owner string, id any, include bool, receipt bool) []byte {
		m := map[string]any{"schema": "farol.ready-update/1", "handle": "fixture", "manifest": map[string]any{}, "operation": nil}
		switch owner {
		case "preparation":
			m["preparation"] = op
		case "operation":
			m["operation"] = op
		case "both":
			m["preparation"] = op
			m["operation"] = op
		case "null-preparation":
			m["preparation"] = nil
		}
		if include {
			m["stagedIdentity"] = id
		}
		if receipt {
			m["observedAt"] = ""
			m["phase"] = "completed"
			m["runningBuildId"] = strings.Repeat("a", 64)
		}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	valid := identity("0", "1", "18446744073709551615")
	maximum := identity("18446744073709551615", "18446744073709551615", "0")
	if r, err := DecodeRetained(record("operation", maximum, true, false)); err != nil || r == nil {
		t.Fatalf("maximum identity rejected: %v", err)
	}
	for _, owner := range []string{"preparation", "operation"} {
		t.Run("valid-"+owner, func(t *testing.T) {
			if r, err := DecodeRetained(record(owner, valid, true, false)); err != nil || r == nil {
				t.Fatalf("valid identity rejected: %v", err)
			}
		})
		t.Run("receipt-"+owner, func(t *testing.T) {
			if r, err := DecodeReceipt(record(owner, valid, true, true)); err != Invalid || r != nil {
				t.Fatalf("receipt admitted identity: %v", err)
			}
		})
	}
	for _, owner := range []string{"", "preparation", "operation"} {
		t.Run("legacy-"+owner, func(t *testing.T) {
			if r, err := DecodeRetained(record(owner, nil, false, false)); err != nil || r == nil {
				t.Fatalf("legacy ready rejected: %v", err)
			}
			if r, err := DecodeReceipt(record(owner, nil, false, true)); err != nil || r == nil {
				t.Fatalf("legacy receipt rejected: %v", err)
			}
		})
	}
	invalid := []struct {
		name, owner string
		id          any
	}{
		{"orphan", "", valid}, {"null-owner", "null-preparation", valid}, {"both-owners", "both", valid},
		{"null", "preparation", nil}, {"array", "preparation", []any{}},
		{"missing-dev", "preparation", map[string]any{"ino": "1", "birthtimeNs": "0"}},
		{"missing-ino", "preparation", map[string]any{"dev": "0", "birthtimeNs": "0"}},
		{"missing-birth", "preparation", map[string]any{"dev": "0", "ino": "1"}},
		{"extra", "preparation", map[string]any{"dev": "0", "ino": "1", "birthtimeNs": "0", "extra": "0"}},
	}
	for _, field := range []string{"dev", "ino", "birthtimeNs"} {
		for _, value := range []any{"", "00", "01", "-1", "+1", " 1", "1 ", "1.0", "1e1", "18446744073709551616", 1, nil, true} {
			id := identity("0", "1", "0")
			id[field] = value
			invalid = append(invalid, struct {
				name, owner string
				id          any
			}{field + "/" + stringValue(value), "preparation", id})
		}
	}
	invalid = append(invalid, struct {
		name, owner string
		id          any
	}{"zero-ino", "operation", identity("0", "0", "0")})
	duplicate := strings.Replace(string(record("operation", valid, true, false)), `"dev":"0"`, `"dev":"0","dev":"0"`, 1)
	if r, err := DecodeRetained([]byte(duplicate)); err != Invalid || r != nil {
		t.Fatalf("duplicate identity field admitted: %v", err)
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if r, err := DecodeRetained(record(tc.owner, tc.id, true, false)); err != Invalid || r != nil {
				t.Fatalf("invalid identity admitted: %v", err)
			}
		})
	}
}

func stringValue(v any) string { b, _ := json.Marshal(v); return string(b) }
