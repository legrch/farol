package route

import "testing"

func TestInspectAndDrain(t *testing.T) {
	h := newHarness(t)
	h.expect("inspect", `{"thread":"t"}`, `{"held":false,"epoch":"0","active":0}`)
	h.started("t", "a")
	h.expect("inspect", `{"thread":"t"}`, `{"held":true,"epoch":"1","active":1}`)
	h.expect("drain", `{}`, `{"owing":false}`)
	h.expect("receive", receive("u", "a"), "refused FAROL_PROVIDER_CLOSED")
}
