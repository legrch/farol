package codec

import (
	"encoding/json"
	"testing"
)

func TestRestoreKeepsWhatTheRecordSaysOfItsHelper(t *testing.T) {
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
			r, err := DecodeRestore(data)
			if err != nil || r.HelperPresent != (mode != "missing") {
				t.Fatalf("helper presence lost: %+v, %v", r, err)
			}
			recorded := mode == "null-start" || mode == "known-start"
			if (r.Helper != nil) != recorded || recorded && (r.Helper.PID != 42 || (r.Helper.ProcessStart != nil) != (mode == "known-start")) {
				t.Fatalf("helper differs from the record: %+v", r.Helper)
			}
		})
	}
}
