package connector

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// The audit detail as sent and as measured against the entry limit.
func TestAuditDetailsGoldenBytes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value process.AuditDetails
		want  string
	}{
		{"AuditFull", process.AuditDetails{
			Command: process.AuditExcerpt{
				State: "filtered",
				Text:  "a<b>&c\u2028ж",
			},
			Stdout: process.AuditExcerpt{
				State:  "withheld",
				Reason: "entry_limit",
			},
			Stderr: process.AuditExcerpt{
				State:  "filtered-truncated",
				Reason: "reason",
				Text:   "text",
			},
		}, `{"command":{"state":"filtered","text":"a\u003cb\u003e\u0026c\u2028ж"},"stdout":{"state":"withheld","reason":"entry_limit"},"stderr":{"state":"filtered-truncated","reason":"reason","text":"text"}}`},
		{"AuditZero", process.AuditDetails{}, `{"command":{"state":""},"stdout":{"state":""},"stderr":{"state":""}}`},
	} {
		got, err := json.Marshal(auditRecord(tc.value))
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
		if size, err := (AuditCodec{}).Size(tc.value); err != nil || size != len(tc.want) {
			t.Error(tc.name, "measured another form", size, err)
		}
		var read auditDetails
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(read, auditRecord(tc.value)) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}
