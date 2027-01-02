package verdict

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
)

func TestOnlyARetiredCodeIsReadAsUnmapped(t *testing.T) {
	for stored, want := range map[string]string{
		`"FAROL_GO_OUTCOME_UNKNOWN"`: `"OPERATION_CODE_UNMAPPED"`,
		`"awaiting_confirmation"`:    `"OPERATION_CODE_UNMAPPED"`,
		`"OPERATION_IO_FAILED"`:      `"OPERATION_IO_FAILED"`,
		`null`:                       `null`,
	} {
		got := Readable(fields.Object{"code": []byte(stored)})
		if string(got["code"]) != want {
			t.Errorf("%s: %s", stored, got["code"])
		}
	}
}
