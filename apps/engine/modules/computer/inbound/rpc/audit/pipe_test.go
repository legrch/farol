package audit

import (
	"maps"
	"slices"
	"testing"

	"github.com/legrch/farol/pkg/envelope"
)

func TestEveryMethodIsClosedAndRefusedWithoutADirectory(t *testing.T) {
	log := openedWith(t, composed(nil))
	for side, methods := range map[string]map[string]envelope.Method{"host": log.Host(), "socket": log.Socket(envelope.Method{})} {
		want := []string{"operation.log.append", "operation.log.flush", "operation.log.labels", "operation.log.snapshot"}
		if side == "socket" {
			want[3] = "operation.log.lookup"
		} else {
			want = append(want, "operation.log.interrupted")
		}
		if got := slices.Sorted(maps.Keys(methods)); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Fatal(side, got)
		}
		for name := range methods {
			body := `{"writer":"w"}`
			switch name {
			case "operation.log.append":
				body = `{"writer":"w","entries":[]}`
			case "operation.log.labels", "operation.log.interrupted":
				body = `{}`
			case "operation.log.lookup":
				body = lookupBody
			}
			if status, code, _ := call(t, methods, name, body); status != "refused" || code != "OPERATION_LOG_UNAVAILABLE" {
				t.Error(name, status, code)
			}
			if _, code, _ := call(t, methods, name, `{"unknown":1}`); code != "invalid_ingress_request" {
				t.Error(name, "open shape", code)
			}
		}
	}
}
