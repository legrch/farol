// Process audit filtering projects complete, bounded execution text for local Activity.
// It is not a guarantee that every unknown secret or personal value is detected.
package process

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// AuditCommand holds only an already projected excerpt, never the original input.
// Its zero value represents unavailable data rather than an unfiltered command.
type AuditCommand struct{ excerpt processdomain.AuditExcerpt }

// ProjectAuditWithCommand combines a pre-filtered command with complete terminal
// streams. It deliberately ignores AuditInput.Command so raw input need not survive
// until the process exits.
func ProjectAuditWithCommand(in AuditInput, command AuditCommand, filter AuditScalarFilter, codec client.AuditCodec) processdomain.AuditDetails {
	commandExcerpt := command.excerpt
	if commandExcerpt.State == "" {
		commandExcerpt = empty("unavailable", "filter_unavailable")
	}
	var details processdomain.AuditDetails
	capture := output.Capture{
		Stdout: in.Stdout, Stderr: in.Stderr,
		OutputDrained: in.OutputDrained, OutputLimited: in.OutputLimited,
		StdoutOffset: in.StdoutOffset, StderrOffset: in.StderrOffset,
		StdoutNext: in.StdoutNext, StderrNext: in.StderrNext,
		StdoutBytes: in.StdoutBytes, StderrBytes: in.StderrBytes,
	}
	if !capture.Complete() {
		details = processdomain.AuditDetails{Command: commandExcerpt, Stdout: empty("unavailable", "source_incomplete"), Stderr: empty("unavailable", "source_incomplete")}
	} else {
		details = processdomain.AuditDetails{Command: commandExcerpt, Stdout: cleanBytes(in.Stdout, filter), Stderr: cleanBytes(in.Stderr, filter)}
	}
	if !fits(details, codec) {
		details = output.WithoutStreams(details)
		if !fits(details, codec) {
			details = output.WithoutCommand(details)
		}
	}
	return details
}

type AuditScalarFilter func(string) (string, error)

type AuditInput struct {
	Command                                                                      string
	Stdout, Stderr                                                               []byte
	OutputDrained, OutputLimited                                                 bool
	StdoutOffset, StderrOffset, StdoutNext, StderrNext, StdoutBytes, StderrBytes uint64
}

// ProjectAuditCommand runs while the original request is available. Retaining the
// result does not retain command input, stdin or environment values.
func ProjectAuditCommand(value string, filter AuditScalarFilter) AuditCommand {
	return AuditCommand{excerpt: applyFilter(func() output.Source { return output.Command(value) }, filter)}
}

func empty(state, reason string) processdomain.AuditExcerpt {
	return processdomain.AuditExcerpt{State: state, Reason: reason}
}

func applyFilter(prepare func() output.Source, filter AuditScalarFilter) (out processdomain.AuditExcerpt) {
	defer func() {
		if recover() != nil {
			out = empty("unavailable", "filter_failed")
		}
	}()
	source := prepare()
	if blocked := source.Rejection(); blocked.State != "" {
		return blocked
	}
	if filter == nil {
		return empty("unavailable", "filter_unavailable")
	}
	filtered, err := filter(source.Masked())
	if err != nil {
		return empty("unavailable", "filter_failed")
	}
	return output.Filtered(filtered)
}

func cleanBytes(value []byte, filter AuditScalarFilter) processdomain.AuditExcerpt {
	return applyFilter(func() output.Source { return output.Stream(value) }, filter)
}

// ProjectAudit must receive reassembled original streams, not independent read pages.
// Unknown or incomplete capture never exposes a prefix or fallback error text.
func ProjectAudit(in AuditInput, filter AuditScalarFilter, codec client.AuditCodec) processdomain.AuditDetails {
	return ProjectAuditWithCommand(in, ProjectAuditCommand(in.Command, filter), filter, codec)
}

// An entry nobody can measure is over the limit.
func fits(details processdomain.AuditDetails, codec client.AuditCodec) bool {
	if codec == nil {
		return false
	}
	size, err := codec.Size(details)
	return err == nil && output.Fits(size)
}
