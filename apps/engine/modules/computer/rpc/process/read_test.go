package process

import "testing"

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
