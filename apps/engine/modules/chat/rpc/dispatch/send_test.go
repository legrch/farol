package dispatch

import (
	"errors"
	"testing"
)

func TestTheNamedTurnIsSentOffTheReader(t *testing.T) {
	if !served(t, &sender{}).Concurrent {
		t.Fatal("the page's answers need the reader")
	}
	for sent, data := range map[bool]string{true: `{"sent":true}`, false: `{"sent":false}`} {
		owner := &sender{sent: sent}
		out, err := call(t, owner, "op", `{"handleId":"turn"}`)
		if err != nil || out.Status != "ok" || string(out.Data) != data || owner.asked != "turn" {
			t.Fatal(out, err, owner.asked)
		}
	}
}

func TestAFailureStaysUnknownAndABadCallAsksNothing(t *testing.T) {
	lost := errors.New("lost")
	owner := &sender{err: lost}
	if out, err := call(t, owner, "op", `{"handleId":"turn"}`); out != nil || err != lost {
		t.Fatal(out, err)
	}
	owner.asked = ""
	for operation, body := range map[string]string{"": `{"handleId":"turn"}`, "op": `{"handleId":"turn","deadlineMillis":"1"}`} {
		if out, err := call(t, owner, operation, body); err != nil || out.Status != "refused" || owner.asked != "" {
			t.Fatal(out, err)
		}
	}
}
