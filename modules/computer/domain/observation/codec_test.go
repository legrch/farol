package observation

import (
	"strings"
	"testing"
)

func TestEvidenceCodecStrict(t *testing.T) {
	base := validObservation().Evidence
	raw, err := EncodeEvidence(base)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseEvidence(raw)
	if err != nil || got != base {
		t.Fatalf("roundtrip %v %v", got, err)
	}
	s := string(raw)
	bad := []string{"", "null", "[]", "{}", s + "{}", s + " false", s[:len(s)-1], strings.Repeat(" ", 2049),
		strings.Replace(s, `"fileId":"335036"`, `"fileId":335036`, 1),
		strings.Replace(s, `"fileId":"335036"`, `"fileId":null`, 1),
		strings.Replace(s, `"fileId":"335036"`, `"fileId":"01"`, 1),
		strings.Replace(s, `"fileId":"335036"`, `"fileId":"335036","fileId":"335036"`, 1),
		strings.Replace(s, `"fileId":"335036"`, `"fileId":"335036","\u0066ileId":"335036"`, 1),
		strings.Replace(s, `"fileId":"335036"`, `"other":"335036"`, 1),
		strings.Replace(s, EvidenceSchema, "future/2", 1),
		strings.Replace(s, "apfs", "smbfs", 1),
		strings.Replace(s, "11111111-2222-3333-4444-555555555555", "00000000-0000-0000-0000-000000000000", 1),
		strings.Replace(s, "11111111-2222-3333-4444-555555555555", "AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE", 1),
		strings.Replace(s, `"birthNanoseconds":"123"`, `"birthNanoseconds":"1000000000"`, 1),
		strings.Replace(s, `"birthSeconds":"1700000000"`, `"birthSeconds":"-1"`, 1),
		string([]byte{0xff, 0xfe}),
	}
	for i, v := range bad {
		if _, err := ParseEvidence([]byte(v)); err == nil {
			t.Errorf("accepted case %d: %s", i, v)
		}
	}
	base.VolumeUUID = ""
	if b, err := EncodeEvidence(base); err == nil || b != nil {
		t.Fatal("invalid encoding succeeded")
	}
}

func FuzzEvidenceCodec(f *testing.F) {
	b, _ := EncodeEvidence(validObservation().Evidence)
	f.Add(b)
	f.Add([]byte(`null`))
	f.Add([]byte(`{"schema":"x"}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		e, err := ParseEvidence(b)
		if err != nil {
			return
		}
		if !e.Valid() {
			t.Fatal("accepted invalid evidence")
		}
		encoded, err := EncodeEvidence(e)
		if err != nil {
			t.Fatal(err)
		}
		again, err := ParseEvidence(encoded)
		if err != nil || again != e {
			t.Fatal("unstable codec")
		}
	})
}
