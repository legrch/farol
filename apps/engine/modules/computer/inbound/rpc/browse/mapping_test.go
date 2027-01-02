package browse

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

func TestAPublicationKeepsEveryPart(t *testing.T) {
	if got := recordOf(&computerv1.AuthorityPublication{
		Fence:              "1",
		StoreRevision:      "2",
		SettingsRevision:   "3",
		Generation:         "4",
		ApprovalDigest:     "5",
		PublishOperationId: "6",
	}); got !=
		(identity.Publication{
			Fence:              "1",
			StoreRevision:      "2",
			SettingsRevision:   "3",
			Generation:         "4",
			ApprovalDigest:     "5",
			PublishOperationID: "6",
		}) {
		t.Fatal(got)
	}
	if recordOf(nil) != (identity.Publication{}) {
		t.Fatal("made up")
	}
}

func TestARootHoldsValidText(t *testing.T) {
	if got := root("/a\xff", authority.RootIdentity{
		Device: "1",
		Inode:  "2",
	}); got.GetPath() != "/a\uFFFD" || got.GetDevice() != "1" || got.GetInode() != "2" {
		t.Fatal(got)
	}
}
