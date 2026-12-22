package turn

import "testing"

func TestDeliveredOutputForbidsAReleaseAndAnAnswerAllowsCompletion(t *testing.T) {
	running, id, _ := runningTurn(t, "t", "a")
	status, code := running.Deliver(id, false)
	if code != "" {
		t.Fatal(code)
	}
	if _, settlement := status.Settle(id, Page{State: PageNotSubmitted}); settlement.Release || settlement.Code != ResultInvalid {
		t.Fatal(settlement)
	}
	completed := Page{State: PageCompleted, Matches: true}
	if _, settlement := status.Settle(id, completed); settlement.Acknowledge {
		t.Fatal("completed without an answer")
	}
	answer, _ := status.Deliver(id, true)
	answer, _ = answer.Deliver(id, false)
	if _, settlement := answer.Settle(id, completed); settlement.Host != HostCompleted || !settlement.Acknowledge {
		t.Fatal(settlement)
	}
	if _, settlement := answer.Settle(id, Page{State: PageCompleted}); settlement.Acknowledge {
		t.Fatal("completed with another answer")
	}
}

func TestOutputOutsideARunningTurnBreaksItsStream(t *testing.T) {
	running, id, _ := runningTurn(t, "t", "a")
	ended, _ := running.Expire(now.Add(Lifetime))
	broken, code := ended.Deliver(id, true)
	if code != StreamInvalid {
		t.Fatal(code)
	}
	_, settlement := broken.Settle(id, Page{State: PageNotSubmitted})
	if settlement.Release || settlement.Task != TaskUnknown {
		t.Fatal("released after output", settlement)
	}
	if _, code := (Route{}).Deliver(7, true); code != StreamInvalid {
		t.Fatal(code)
	}
}

func TestABrokenStreamStaysBroken(t *testing.T) {
	running, id, _ := runningTurn(t, "t", "a")
	answered, _ := running.Deliver(id, true)
	broken, code := answered.Break(id)
	if code != StreamInvalid {
		t.Fatal(code)
	}
	if _, code := broken.Deliver(id, true); code != StreamInvalid {
		t.Fatal(code)
	}
	_, settlement := broken.Settle(id, Page{State: PageCompleted, Matches: true})
	if settlement.Code != StreamInvalid || settlement.Acknowledge {
		t.Fatal(settlement)
	}
}

// The call of a settled turn may still be on its way to the host: a late word
// from its page must not break what was already decided.
func TestLateOutputOfASettledTurnChangesNothing(t *testing.T) {
	running, id, _ := runningTurn(t, "t", "a")
	running, call := called(t, running, id, first16)
	settled, _ := running.Settle(id, Page{State: PageUnknown})
	delivered, code := settled.Deliver(id, true)
	broken, again := delivered.Break(id)
	if pending, ok := broken.Pending(id); code != StreamInvalid || again != StreamInvalid || !ok || pending != call.ID {
		t.Fatal(code, again, ok)
	}
}
