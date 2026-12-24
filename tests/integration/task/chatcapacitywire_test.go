package task_test

// Framed Root + actual Chat queue. All physical and persistence ports are
// controlled; neither a native process nor an installed browser is involved.
import (
	"fmt"
	"strconv"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// dispatched asks Go to give the turn a page and send it.
func dispatched(t *testing.T, peer *taskWireTestPeer, operation, handle string) wire.Response {
	t.Helper()
	return peer.call("chat.conversation.dispatch", operation, chatComputerWireJSON(t, wire.ChatDispatch{HandleId: handle}))
}

func TestChatDispatchCapacityKeepsSixthQueuedBeforeAnyEffect(t *testing.T) {
	f := newChatComputerFixture(t)
	f.physical.distinctViews = true
	computer, _, _, _ := f.computer(t)
	peer := chatComputerWireConnect(t, f, computer)
	var sixth wire.ChatHandle
	for n := 0; n < 6; n++ {
		h := taskWireTestData[wire.ChatHandle](t, peer.call("chat.conversation.create", fmt.Sprintf("create-%d", n), chatComputerWireJSON(t, chatComputerInput(false))), "ChatHandle")
		if n == 5 {
			sixth = h
			break
		}
		if got := taskWireTestData[wire.ChatDispatched](t, dispatched(t, peer, fmt.Sprintf("dispatch-%d", n), h.HandleId), "ChatDispatched"); !got.Sent {
			t.Fatal("not sent", n)
		}
		sent := f.journal.entries[len(f.journal.entries)-1].After.Binding
		if sent.Reservation.Identity.OperationID != h.Binding.OperationId || int(sent.Reservation.Ordinal) != n+1 {
			t.Fatal("global FIFO owner crossed", sent.Reservation, h)
		}
	}
	before := len(f.journal.entries)
	if got := taskWireTestData[wire.ChatDispatched](t, dispatched(t, peer, "dispatch-sixth", sixth.HandleId), "ChatDispatched"); got.Sent {
		t.Fatal("a sixth page was given")
	}
	if len(f.journal.entries) != before || f.physical.prepares != 5 || f.physical.sends != 5 || f.count("reserve") != 5 || f.count("dispatch") != 5 {
		t.Fatal("sixth capacity check caused an effect")
	}
	state := taskWireTestData[wire.ChatSubmissionState](t, peer.call("chat.conversation.submission", "", chatComputerWireJSON(t, wire.ChatHandleRequest{HandleId: sixth.HandleId})), "ChatSubmissionState")
	if state.Handle != sixth || state.State != "not-dispatched" {
		t.Fatal("sixth queued identity lost", state)
	}
}

func TestChatDispatchLostJournalReceiptStaysUnknown(t *testing.T) {
	f := newChatComputerFixture(t)
	computer, _, _, _ := f.computer(t)
	peer := chatComputerWireConnect(t, f, computer)
	h := taskWireTestData[wire.ChatHandle](t, peer.call("chat.conversation.create", "create", chatComputerWireJSON(t, chatComputerInput(false))), "ChatHandle")
	f.journal.fail = "reserve"
	response := dispatched(t, peer, "dispatch-unknown", h.HandleId)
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
	handle := taskWireTestData[wire.ChatHandle](t, peer.call("chat.conversation.create", "create", chatComputerWireJSON(t, chatComputerInput(false))), "ChatHandle")
	far := strconv.FormatInt(time.Now().Add(20*time.Second).UnixMilli(), 10)
	response := peer.call("chat.conversation.observe", "far", chatComputerWireJSON(t, wire.ChatAction{HandleId: handle.HandleId, DeadlineMillis: far}))
	if response.Result == nil || response.Result.Status != "refused" || response.Result.Code == nil || *response.Result.Code != "invalid_ingress_request" {
		t.Fatal("admitted an out-of-range deadline", response)
	}
	if f.count("reserve") != 0 || f.physical.prepares != 0 || f.physical.sends != 0 {
		t.Fatal("refused deadline reached reservation or the browser")
	}
}
