package codec

import (
	"encoding/json"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

func TestParsingNeverInfersLegacyHelperTermination(t *testing.T) {
	op := acceptedOperation()
	base := map[string]any{"schema": "farol.update-restore-intent/1", "action": "rollback", "operation": op, "priorPhase": "verified"}
	for _, mode := range []string{"missing", "null", "null-start", "known-start"} {
		t.Run(mode, func(t *testing.T) {
			v := make(map[string]any)
			for k, x := range base {
				v[k] = x
			}
			switch mode {
			case "null":
				v["helper"] = nil
			case "null-start":
				v["helper"] = map[string]any{"pid": 42, "processStart": nil}
			case "known-start":
				v["helper"] = map[string]any{"pid": 42, "processStart": "same child"}
			}
			data, _ := json.Marshal(v)
			r, err := DecodeRestore(data, op)
			if err != nil || r.HelperPresent != (mode != "missing") {
				t.Fatalf("helper presence lost: %+v, %v", r, err)
			}
			var h *release.Helper
			if r.Helper != nil {
				h = &release.Helper{PID: r.Helper.PID}
				if r.Helper.ProcessStart != nil {
					h.ProcessStart = *r.Helper.ProcessStart
				}
			}
			if release.HelperEnded(h, release.ProcessObservation{PID: 42, State: release.ProcessUnknown}) {
				t.Fatal("retained JSON established process termination")
			}
		})
	}
}
