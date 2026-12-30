package process

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// projectTerminalDetails accepts only the original validated terminal result.
// The caller supplies a command filtered before it entered any audit queue or store.
// A missing filter is deliberately unavailable, never an unfiltered fallback.
func projectTerminalDetails(result TerminalResult, command AuditCommand, filter AuditScalarFilter, codec client.AuditCodec) (processdomain.AuditDetails, bool) {
	if !ValidTerminalResult(result) {
		return processdomain.AuditDetails{}, false
	}
	if result.Intent.Seal.Full {
		unavailable := empty("unavailable", "filter_unavailable")
		return processdomain.AuditDetails{Command: unavailable, Stdout: unavailable, Stderr: unavailable}, true
	}
	o := result.Observation
	return ProjectAuditWithCommand(AuditInput{
		Stdout: o.Stdout, Stderr: o.Stderr,
		OutputDrained: o.OutputDrained, OutputLimited: o.OutputLimitReached,
		StdoutOffset: o.StdoutOffset, StderrOffset: o.StderrOffset,
		StdoutNext: o.StdoutNext, StderrNext: o.StderrNext,
		StdoutBytes: o.StdoutBytes, StderrBytes: o.StderrBytes,
	}, command, filter, codec), true
}
