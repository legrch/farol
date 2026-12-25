package recovery

import (
	"crypto/sha256"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestPreparedDigestInputBytes(t *testing.T) {
	const record = `{"Version":1,"Stage":"HOST_ACKNOWLEDGED","Origin":"","Publication":{"Binding":{"ProfileID":"","BackendGeneration":"","BuildID":"","HostLifetimeID":"","ChildLaunchID":"","ParentRoot":{"Device":0,"Inode":0,"OwnerUID":0},"ChatRoot":{"Device":0,"Inode":0,"OwnerUID":0}},"HandoffID":"","ReceiptDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"Receipt":{"Write":{"Scope":{"ProfileID":"","BackendGeneration":""},"Root":{"Device":0,"Inode":0,"OwnerUID":0},"PreviousRevision":0,"Revision":0,"Turns":null},"PublicationDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"ACK":null,"Terminal":null,"Consumption":null}`
	got, err := (Digests{}).RecordDigest(handoff.Record{Version: 1, Stage: handoff.Acknowledged})
	if err != nil || got != sha256.Sum256([]byte(record)) {
		t.Fatal("record spelling changed", err)
	}
	const files = `{"a":{"Device":1,"Inode":2,"Mode":3,"OwnerUID":4,"SHA256":[5,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"b\u003c":{"Device":0,"Inode":0,"Mode":0,"OwnerUID":0,"SHA256":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}}`
	got, err = (Digests{}).FilesDigest(map[string]store.RecoveryFile{"b<": {}, "a": {Device: 1, Inode: 2, Mode: 3, OwnerUID: 4, SHA256: [32]byte{5}}})
	if err != nil || got != sha256.Sum256([]byte(files)) {
		t.Fatal("inventory spelling changed", err)
	}
}
