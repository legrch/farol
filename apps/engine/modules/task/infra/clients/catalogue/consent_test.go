package catalogue

import (
	"encoding/json"
	"testing"
)

func TestConsentMethodsAndRPCIdentifiers(t *testing.T) {
	if !Consent("applyPatchApproval") || Consent("item/tool/call") || Consent("") {
		t.Fatal("consent classification")
	}
	for _, id := range []string{`"abc"`, `7`, `-9007199254740991`} {
		if !RPCID(json.RawMessage(id)) {
			t.Fatalf("%s refused", id)
		}
	}
	for _, id := range []string{`9007199254740992`, `1.5`, `null`, `{}`, `""`, `"a b"`} {
		if RPCID(json.RawMessage(id)) {
			t.Fatalf("%s accepted", id)
		}
	}
}
