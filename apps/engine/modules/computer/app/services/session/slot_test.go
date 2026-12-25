package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func hostOf(runtime string) repo.ConnectorHost { return repo.ConnectorHost{RuntimeID: runtime} }

// The accessors return copies: changing a returned value never changes the
// slot.
func TestSlotAccessorsReturnCopies(t *testing.T) {
	h := newHarness(t)
	slot := h.open("first")
	opened := slot.Opened()
	opened.AdmissionOperationID = "changed"
	host := slot.Host()
	host.RuntimeID = "changed"
	publication := slot.Publication()
	publication.Fence = "changed"
	attachment := slot.Attachment()
	attachment.name = "changed"
	if slot.Opened().AdmissionOperationID == "changed" || slot.Host().RuntimeID != "runtime" || slot.Publication().Fence != "1" || slot.Attachment().name != "first" {
		t.Fatal("an accessor exposed slot state")
	}
	if slot.Transport() != h.transport || slot.Closing() || slot.StartupUncertain() || slot.ChallengeDigest() != "challenge" ||
		slot.CheckParentID() != "" || slot.ExpectedStatusCheckID() != "" || slot.StatusCheckID() != "" || slot.StatusSendRecorded() {
		t.Fatal("started slot", slot)
	}
	if slot.Opened().Endpoint != (connector.Endpoint{Binding: h.binding, SocketPath: "/fixture.sock", Token: "token"}) {
		t.Fatal("opened endpoint")
	}
}

// Binding and Execution read exactly the fields Open's launch record never
// writes.
func TestSlotNarrowReadsKeepTheirValueAcrossTheLaunchRecord(t *testing.T) {
	h := newHarness(t)
	slot := h.service.install(SlotSpec[parts]{Guard: guardDouble{h.calls}, Owner: h.owner, Attachment: parts{"first"}})
	execution := connector.Execution{OwnerID: "owner", TurnID: "turn", Generation: "1"}
	slot.opened = connector.Opened{Endpoint: h.transport.endpoint, Execution: execution}
	file, digest := "launch.json", "digest"
	slot.opened.LaunchFile, slot.opened.LaunchSHA256 = &file, &digest
	if slot.Binding() != h.binding || slot.Execution() != execution || *slot.Opened().LaunchFile != "launch.json" {
		t.Fatal("narrow reads", slot.Binding(), slot.Execution())
	}
}
