package exchange

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestEveryCommandHasItsLeaseAndDeadline(t *testing.T) {
	lease := turn.Reservation{Identity: turn.Identity{ProfileID: "profile", Generation: 11}, BackendGeneration: "backend", Ordinal: 3, Generation: 12}
	binding := turn.Binding{Reservation: lease, Document: turn.Document{ViewID: "view"}}
	for i, command := range []browser.Command{
		browser.PrepareCommand{Lease: lease, DeadlineMillis: 101},
		browser.VerifySendCommand{Binding: binding, DeadlineMillis: 102},
		browser.SendCommand{Binding: binding, DeadlineMillis: 103},
		browser.ObserveCommand{Binding: binding, DeadlineMillis: 104},
		browser.CancelCommand{Binding: binding, DeadlineMillis: 105},
		browser.DisposeCommand{Lease: lease, DeadlineMillis: 106},
	} {
		if got, deadline, ok := bounds(command); !ok || got != lease || deadline != uint64(101+i) {
			t.Fatalf("%T: %v %d %t", command, got, deadline, ok)
		}
	}
	if _, _, ok := bounds(nil); ok {
		t.Fatal("no command has a lease")
	}
}

func pinnedCommands() []browser.Command {
	return []browser.Command{
		browser.PrepareCommand{Target: conversation.Target{Required: selection.RequiredControls{Effort: true, Connector: true}, Mode: "owned-saved", ConversationID: "conversation", PreviousUserTurnID: "previous-user", PreviousReplyID: "previous-reply", Selection: pinnedSelection("target"), Resolution: selection.ModelResolution{RequestedAlias: "requested-alias", RequestedExecutor: "requested-executor", RequestedEffort: "requested-effort", RequestedMode: "requested-mode", Resolved: pinnedSelection("resolved"), ConfigSHA256: "config", TranslationID: "translation"}}, Lease: pinnedLease(), DeadlineMillis: 101},
		browser.VerifySendCommand{Required: selection.RequiredControls{Model: true}, Binding: pinnedBinding(), Requested: pinnedSelection("requested"), PreviousUserTurnID: "previous-user", PreviousReplyID: "previous-reply", IntentDigest: strings.Repeat("b", 64), DeadlineMillis: 102},
		browser.SendCommand{Binding: pinnedBinding(), Verification: pinnedVerification(), IntentDigest: strings.Repeat("a", 64), Prompt: "Useful text", DeadlineMillis: 103},
		browser.ObserveCommand{Binding: pinnedBinding(), AfterSequence: 9007199254740993, Limit: 128, DeadlineMillis: 104},
		browser.CancelCommand{Binding: pinnedBinding(), DeadlineMillis: 105},
		browser.DisposeCommand{Lease: pinnedLease(), DeadlineMillis: 106},
	}
}

func TestBrowserExchangeCommandBytes(t *testing.T) {
	for i, command := range pinnedCommands() {
		want := pinnedCommandBytes[i]
		kind, body, err := encode(command)
		if err != nil || kind != want.kind || string(body) != want.body {
			t.Fatalf("%s: %v\n%s", kind, err, body)
		}
	}
	for _, limit := range []int{0, 129} {
		if _, _, err := encode(browser.ObserveCommand{Binding: pinnedBinding(), Limit: limit}); err == nil || err.Error() != "browser_command_invalid" {
			t.Fatal("observe limit", limit, err)
		}
	}
	if _, _, err := encode(browser.ObserveCommand{Binding: pinnedBinding(), Limit: 1}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := encode(nil); err == nil || err.Error() != "browser_command_invalid" {
		t.Fatal("nil command", err)
	}
	if _, _, err := encode(browser.SendCommand{Binding: pinnedBinding(), Verification: pinnedVerification()}); err == nil {
		t.Fatal("command outside the wire schema encoded")
	}
}

// The bytes below were captured from the exchange before it left boot.
var pinnedCommandBytes = []struct{ kind, body string }{
	{"prepare", `{"target":{"mode":"owned-saved","conversationId":"conversation","previousUserTurnId":"previous-user","previousReplyId":"previous-reply","selection":{"provider":"target-provider","alias":"target-alias","accountId":"target-account","modelId":"target-model","effort":"target-effort","mode":"target-mode","connectorId":"target-connector","connectorGrantId":"target-grant","toolsEnabled":true},"resolution":{"requestedAlias":"requested-alias","requestedExecutor":"requested-executor","requestedEffort":"requested-effort","requestedMode":"requested-mode","configSHA256":"config","translationId":"translation","resolved":{"provider":"resolved-provider","alias":"resolved-alias","accountId":"resolved-account","modelId":"resolved-model","effort":"resolved-effort","mode":"resolved-mode","connectorId":"resolved-connector","connectorGrantId":"resolved-grant","toolsEnabled":true}},"required":{"model":false,"effort":true,"mode":false,"connector":true}},"lease":` + pinnedLeaseJSON + `,"deadlineMillis":"101"}`},
	{"verify-send", `{"binding":` + pinnedBindingJSON + `,"requested":{"provider":"requested-provider","alias":"requested-alias","accountId":"requested-account","modelId":"requested-model","effort":"requested-effort","mode":"requested-mode","connectorId":"requested-connector","connectorGrantId":"requested-grant","toolsEnabled":true},"previousUserTurnId":"previous-user","previousReplyId":"previous-reply","intentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","deadlineMillis":"102","required":{"model":true,"effort":false,"mode":false,"connector":false}}`},
	{"send", `{"binding":` + pinnedBindingJSON + `,"verification":` + pinnedVerificationJSON + `,"intentDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","prompt":"Useful text","deadlineMillis":"103"}`},
	{"observe", `{"binding":` + pinnedBindingJSON + `,"afterSequence":"9007199254740993","limit":128,"deadlineMillis":"104"}`},
	{"cancel", `{"binding":` + pinnedBindingJSON + `,"deadlineMillis":"105"}`},
	{"dispose", `{"lease":` + pinnedLeaseJSON + `,"deadlineMillis":"106"}`},
}
