package intent

import (
	"errors"
	"testing"

	intentdomain "github.com/legrch/farol/modules/computer/domain/intent"
)

// A known refusal of the intent domain is classified only for the four methods
// that have one; withdrawal and admission leave it unknown.
func TestOnlyKnownRefusalsAreRefused(t *testing.T) {
	for method, body := range methodBodies() {
		f := newFixture()
		f.owner.err = intentdomain.Refusal("read_intent_code")
		out, err := f.call(t, method, "operation", body)
		if method == "chat.readintent.withdraw" || method == "chat.turn" {
			if out != nil || err == nil {
				t.Fatal(method, out, err)
			}
		} else if err != nil || out.Status != "refused" || out.Code != "read_intent_code" {
			t.Fatal(method, out, err)
		}
		f.owner.err = errors.New("unknown")
		if out, err := f.call(t, method, "operation", body); out != nil || err != f.owner.err {
			t.Fatal(method, out, err)
		}
	}
}
