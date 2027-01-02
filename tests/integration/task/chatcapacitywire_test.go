package task_test

// Framed Root + actual Chat queue. All physical and persistence ports are
// controlled; neither a native process nor an installed browser is involved.
import (
	"fmt"
	"strconv"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/taskfixture"
)

// progressed asks Go for the next step of the turn, which sends a queued one.
func progressed(t *testing.T, peer *taskfixture.TaskWireTestPeer, operation, handle string) wire.Response {
	t.Helper()
	deadline := strconv.FormatInt(time.Now().Add(10*time.Second).UnixMilli(), 10)
	return peer.Call("chat.conversation.observe", operation, chatComputerWireJSON(t, wire.ChatAction{
		HandleId:       handle,
		DeadlineMillis: deadline,
	}))
}

func TestChatDispatchCapacityKeepsSixthQueuedBeforeAnyEffect(t *testing.T) {
	f := newChatComputerFixture(t)
	f.physical.distinctViews = true
	computer, _, _, _ := f.computer(t)
	peer := chatComputerWireConnect(t, f, computer)
	var sixth wire.ChatHandle
	for n := 0; n < 6; n++ {
		h := taskfixture.TaskWireTestData[wire.ChatHandle](t, peer.Call("chat.conversation.create", fmt.Sprintf("create-%d", n), chatComputerWireJSON(t, chatComputerInput(false))), "ChatHandle")
		if n == 5 {
			sixth = h
			break
		}
		taskfixture.TaskWireTestData[wire.Empty](t, progressed(t, peer, fmt.Sprintf("dispatch-%d", n), h.HandleId), "Empty")
		if f.physical.sends != n+1 || f.physical.observes != 0 {
			t.Fatal("not sent", n)
		}
		sent := f.records.entries[len(f.records.entries)-1].After.Binding
		if sent.Reservation.Identity.OperationID != h.Binding.OperationId || int(sent.Reservation.Ordinal) != n+1 {
			t.Fatal("global FIFO owner crossed", sent.Reservation, h)
		}
	}
	before := len(f.records.entries)
	taskfixture.TaskWireTestData[wire.Empty](t, progressed(t, peer, "dispatch-sixth", sixth.HandleId), "Empty")
	if len(f.records.entries) != before || f.physical.prepares != 5 || f.physical.sends != 5 || f.count("reserve") != 5 || f.count("dispatch") != 5 {
		t.Fatal("sixth capacity check caused an effect")
	}
	state := taskfixture.TaskWireTestData[wire.ChatState](t, peer.Call("chat.conversation.state", "", chatComputerWireJSON(t, wire.ChatHandleRequest{HandleId: sixth.HandleId})), "ChatState")
	if state.Handle != sixth || state.Phase != "pending" || state.HasResult {
		t.Fatal("sixth queued identity lost", state)
	}
}

func TestChatDispatchLostJournalReceiptStaysUnknown(t *testing.T) {
	f := newChatComputerFixture(t)
	computer, _, _, _ := f.computer(t)
	peer := chatComputerWireConnect(t, f, computer)
	h := taskfixture.TaskWireTestData[wire.ChatHandle](t, peer.Call("chat.conversation.create", "create", chatComputerWireJSON(t, chatComputerInput(false))), "ChatHandle")
	f.records.fail = "reserve"
	response := progressed(t, peer, "dispatch-unknown", h.HandleId)
	if response.Result == nil || response.Result.Status != "unknown" || response.Result.Code == nil || *response.Result.Code == "CHAT_CAPACITY" {
		t.Fatal("uncertain publication became harmless capacity", response)
	}
	if f.count("reserve") != 1 || f.physical.prepares != 0 || f.physical.sends != 0 {
		t.Fatal("lost receipt caused browser effect or replay")
	}
}

func TestChatIngressRefusesADeadlineTheBrowserExchangeCannotHonor(t *testing.T) {
	f := newChatComputerFixture(t)
	computer, _, _, _ := f.computer(t)
	peer := chatComputerWireConnect(t, f, computer)
	handle := taskfixture.TaskWireTestData[wire.ChatHandle](t, peer.Call("chat.conversation.create", "create", chatComputerWireJSON(t, chatComputerInput(false))), "ChatHandle")
	// The deadline bounds only a look, so the turn is sent first.
	if sent := progressed(t, peer, "send", handle.HandleId); sent.Result == nil || sent.Result.Status != "ok" || f.physical.sends != 1 {
		t.Fatal("the turn was not sent", sent, f.physical.sends)
	}
	far := strconv.FormatInt(time.Now().Add(20*time.Second).UnixMilli(), 10)
	response := peer.Call("chat.conversation.observe", "far", chatComputerWireJSON(t, wire.ChatAction{
		HandleId:       handle.HandleId,
		DeadlineMillis: far,
	}))
	if response.Result == nil || response.Result.Status != "refused" || response.Result.Code == nil || *response.Result.Code != "invalid_ingress_request" {
		t.Fatal("admitted an out-of-range deadline", response)
	}
	if f.physical.sends != 1 || f.physical.observes != 0 {
		t.Fatal("a refused deadline reached the browser")
	}
}
