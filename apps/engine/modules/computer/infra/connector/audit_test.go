package connector

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// The audit detail as sent and as measured against the entry limit.
func TestAuditDetailsGoldenBytes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value process.AuditDetails
		want  string
	}{
		{"AuditFull", process.AuditDetails{Command: process.AuditExcerpt{State: "filtered", Text: "a<b>&c\u2028ж"}, Stdout: process.AuditExcerpt{State: "withheld", Reason: "entry_limit"}, Stderr: process.AuditExcerpt{State: "filtered-truncated", Reason: "reason", Text: "text"}}, `{"command":{"state":"filtered","text":"a\u003cb\u003e\u0026c\u2028ж"},"stdout":{"state":"withheld","reason":"entry_limit"},"stderr":{"state":"filtered-truncated","reason":"reason","text":"text"}}`},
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

func keepAudit(value string) (string, error) { return value, nil }

// projectAudit filters the command and then projects it with the streams, as a
// start and then an end do.
func projectAudit(command string, in processsvc.AuditInput) process.AuditDetails {
	return processsvc.ProjectAuditWithCommand(in, processsvc.ProjectAuditCommand(command, keepAudit), keepAudit, AuditCodec{})
}

func completeAudit(stdout, stderr string) processsvc.AuditInput {
	return processsvc.AuditInput{Stdout: []byte(stdout), Stderr: []byte(stderr), OutputDrained: true, StdoutNext: uint64(len(stdout)), StdoutBytes: uint64(len(stdout)), StderrNext: uint64(len(stderr)), StderrBytes: uint64(len(stderr))}
}

// The application's excerpt and entry limits.
const auditExcerptLimit, auditEntryLimit = 2 * 1024, 12 * 1024

func TestProjectionBoundsEncodedEntry(t *testing.T) {
	quotes := strings.Repeat("\"", auditExcerptLimit)
	got := projectAudit(quotes, completeAudit(quotes, quotes))
	encoded, err := json.Marshal(auditRecord(got))
	if err != nil || len(encoded) > auditEntryLimit {
		t.Fatal("encoded entry exceeded limit")
	}
}

func TestProjectionBoundsEncodedEntryWhenOutputIsIncomplete(t *testing.T) {
	in := completeAudit("partial", "")
	in.OutputLimited = true
	got := projectAudit(strings.Repeat("&", auditExcerptLimit), in)
	encoded, err := json.Marshal(auditRecord(got))
	if err != nil || len(encoded) > auditEntryLimit || got.Command.State != "withheld" || got.Command.Reason != "entry_limit" || got.Stdout.Reason != "source_incomplete" || got.Stderr.Reason != "source_incomplete" {
		t.Fatal("incomplete capture exceeded encoded entry limit")
	}
}

// The entry bound is inclusive: exactly the limit in encoded bytes is kept and
// one more withholds the output streams.
func TestProjectionEntryBoundIsExact(t *testing.T) {
	command, stdout, stderr := strings.Repeat(">", 900), strings.Repeat("<", 900), strings.Repeat("&", 227)+"aaaa"
	got := projectAudit(command, completeAudit(stdout, stderr))
	encoded, err := json.Marshal(auditRecord(got))
	if err != nil || len(encoded) != auditEntryLimit || got.Command.Text != command || got.Stdout.Text != stdout || got.Stderr.Text != stderr {
		t.Fatal("an entry of exactly the limit was not kept", len(encoded), err)
	}
	got = projectAudit(command, completeAudit(stdout, stderr+"a"))
	withheld := process.AuditExcerpt{State: "withheld", Reason: "entry_limit"}
	if got.Command.Text != command || got.Stdout != withheld || got.Stderr != withheld {
		t.Fatalf("one byte over the limit: %+v", got)
	}
}
