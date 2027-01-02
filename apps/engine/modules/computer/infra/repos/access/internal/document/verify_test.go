package document

import (
	"bytes"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestFilePolicyPureUnknownAndMalformedStateRefuses(t *testing.T) {
	b, s := filePolicyState(t, authority.RootScopedFiles)
	for _, where := range []string{"approval", "main", "child"} {
		d := stateDocument(b, s)
		unknown := authority.FilePolicy("unknown")
		if where == "approval" {
			d.Approval.FilePolicy = &unknown
		} else {
			v := d.Participants[where]
			v.Policy.FilePolicy = &unknown
			d.Participants[where] = v
		}
		raw, err := encodeDocument(d)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DecodeState(b, raw); err == nil {
			t.Fatalf("accepted unknown %s mode", where)
		}
	}
	raw, _ := EncodeState(b, s)
	for _, malformed := range [][]byte{
		bytes.Replace(raw, []byte(`"filePolicy":"approved-roots-v1"`), []byte(`"filePolicy":null`), 1),
		bytes.Replace(raw, []byte(`"filePolicy":"approved-roots-v1"`), []byte(`"filePolicy":7`), 1),
		bytes.Replace(raw, []byte(`"filePolicy":"approved-roots-v1"`), []byte(`"filePolicy":"approved-roots-v1","filePolicy":"approved-roots-v1"`), 1),
		bytes.Replace(raw, []byte(`"filePolicy"`), []byte(`"FilePolicy"`), 1),
		bytes.Replace(raw, []byte(`"network":"none",`), nil, 1),
		append(bytes.Clone(raw), []byte("{}")...),
	} {
		if _, err := DecodeState(b, malformed); err == nil {
			t.Fatal("malformed stored policy became trusted")
		}
	}
	s.Approval.FilePolicy = "unknown"
	if ValidApproval(*s.Approval, b) {
		t.Fatal("unknown owner ingress")
	}
	p := s.Participants["main"].Value.Grant.Policy
	p.FilePolicy = "unknown"
	if ValidPolicy(p) {
		t.Fatal("unknown participant ingress")
	}
}
