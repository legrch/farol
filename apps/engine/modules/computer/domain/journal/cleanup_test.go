package journal

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestRemovalDigestHashesTheDesktopText(t *testing.T) {
	sum := func(prior string) string {
		s := sha256.Sum256([]byte(`{"schema":1,"parentOperationId":"parent","effectId":"effect","rootDevice":"1","rootInode":"2","priorReceiptDigest":` +
			prior + `,"readback":"verified-absent"}`))
		return hex.EncodeToString(s[:])
	}
	removal := Removal{
		ParentOperationID: "parent",
		EffectID:          "effect",
		RootDevice:        "1",
		RootInode:         "2",
	}
	if got := removal.Digest(); got != sum("null") {
		t.Fatal("without a receipt", got)
	}
	removal.Prior = "abc"
	if got := removal.Digest(); got != sum(`"abc"`) {
		t.Fatal("with a receipt", got)
	}
}
