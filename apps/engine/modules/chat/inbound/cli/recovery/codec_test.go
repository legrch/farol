package recovery

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// The prepared observation's output spelling, independent of its Go type.
func TestPreparedEmptyInspectionJSONGolden(t *testing.T) {
	root := journal.Root{Device: 1, Inode: 4, OwnerUID: 501}
	value := domainrecovery.PreparedEmptyInspection{Schema: "farol-prepared-empty-inspection/1", ObserverBuildID: "observer", ProfileID: "p1", Publication: handoff.Publication{Binding: handoff.Binding{ProfileID: "p1", BackendGeneration: "next", BuildID: "build", HostLifetimeID: "host", ChildLaunchID: "child", ParentRoot: journal.Root{Device: 1, Inode: 2, OwnerUID: 501}, ChatRoot: root}, HandoffID: "handoff", ReceiptDigest: [32]byte{9}},
		Acknowledgement: domainrecovery.Acknowledgement{HandoffID: "handoff", ReceiptDigest: "09", AckDigest: "0a"}, LifecycleSHA: "0b", ArchiveDigest: "0c", NewChatRoot: root}
	want := `{"schema":"farol-prepared-empty-inspection/1","observerBuildId":"observer","profileId":"p1","publication":{"Binding":{"ProfileID":"p1","BackendGeneration":"next","BuildID":"build","HostLifetimeID":"host","ChildLaunchID":"child","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":4,"OwnerUID":501}},"HandoffID":"handoff","ReceiptDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"acknowledgement":{"handoffId":"handoff","receiptDigest":"09","ackDigest":"0a"},"lifecycleSHA":"0b","archiveInventoryDigest":"0c","newChatRoot":{"Device":1,"Inode":4,"OwnerUID":501}}`
	if raw, err := EncodeInspection(value); err != nil || string(raw) != want {
		t.Fatalf("prepared observation spelling changed: %v\n got %s\nwant %s", err, raw, want)
	}
}
