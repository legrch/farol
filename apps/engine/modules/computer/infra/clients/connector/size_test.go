package connector

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func keepAudit(value string) (string, error) { return value, nil }

// projectAudit filters the command and then projects it with the streams, as a
// start and then an end do.
func projectAudit(command string, in output.Capture) process.AuditDetails {
	return output.Project(in, output.ProjectCommand(command, keepAudit), keepAudit, AuditCodec{}.Size)
}

func completeAudit(stdout, stderr string) output.Capture {
	return output.Capture{
		Stdout:        []byte(stdout),
		Stderr:        []byte(stderr),
		OutputDrained: true,
		StdoutNext:    uint64(len(stdout)),
		StdoutBytes:   uint64(len(stdout)),
		StderrNext:    uint64(len(stderr)),
		StderrBytes:   uint64(len(stderr)),
	}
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
	withheld := process.AuditExcerpt{
		State:  "withheld",
		Reason: "entry_limit",
	}
	if got.Command.Text != command || got.Stdout != withheld || got.Stderr != withheld {
		t.Fatalf("one byte over the limit: %+v", got)
	}
}
