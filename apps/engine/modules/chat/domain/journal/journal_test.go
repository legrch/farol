package journal

import "testing"

func TestOnlySettlementIsWrittenByAFrozenOwner(t *testing.T) {
	for kind, settles := range map[Kind]bool{
		Admit:               false,
		Enqueue:             false,
		PromoteConversation: false,
		Reserve:             false,
		Prepared:            false,
		Dispatch:            false,
		SendSettled:         false,
		Accept:              true,
		AwaitOwner:          true,
		Delta:               true,
		Finish:              true,
		Cancel:              true,
		Acknowledge:         true,
		Settle:              true,
		Release:             true,
		Resume:              false,
		RequestComputer:     false,
		ResolveComputer:     false,
		SettlePrepared:      false,
		"":                  false,
		"unknown-kind":      false,
	} {
		if kind.Settles() != settles {
			t.Error(kind, settles)
		}
	}
}
