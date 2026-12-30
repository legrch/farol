package process

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestReadRefusesAnOffsetBeyondTheLimit(t *testing.T) {
	for _, value := range []string{"4194305", "18446744073709551615"} {
		for _, stderr := range []bool{false, true} {
			r, body := route(t), readBody()
			if stderr {
				body.StderrOffset = value
			} else {
				body.StdoutOffset = value
			}
			out, err := r.call(t, t.Context(), "computer.process.read", "", encoded(t, body))
			if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || r.built != 0 || r.checked != 0 {
				t.Fatal(value, out, err)
			}
		}
	}
}

func TestOnlyFullAdmitsAbsolutePositionsBeyondRetention(t *testing.T) {
	r, body := routeWith(t, slotStub{commands: authority.FullCommands}), readBody()
	body.StdoutOffset = "4194305"
	out, err := r.call(t, t.Context(), "computer.process.read", "", encoded(t, body))
	if err != nil || out.Code != "PROCESS_UNAVAILABLE" || r.checked != 1 || r.built != 1 {
		t.Fatal(out, err)
	}
	body.Tail = new(true)
	out, err = r.call(t, t.Context(), "computer.process.read", "", encoded(t, body))
	if err != nil || out.Code != "invalid_ingress_request" || r.checked != 1 {
		t.Fatal("mixed cursor", out, err)
	}
}
