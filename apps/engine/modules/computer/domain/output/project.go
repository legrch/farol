// Process audit filtering projects complete, bounded execution text for local Activity.
// It is not a guarantee that every unknown secret or personal value is detected.

package output

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Filter masks one complete scalar of audit text.
type Filter func(string) (string, error)

// Size measures the details of one entry as they are stored.
type Size func(process.AuditDetails) (int, error)

// CommandExcerpt holds only an already projected excerpt, never the original input.
// Its zero value represents unavailable data rather than an unfiltered command.
type CommandExcerpt struct {
	excerpt process.AuditExcerpt
}

// ProjectCommand runs while the original request is available. Retaining the
// result does not retain command input, stdin or environment values.
func ProjectCommand(value string, filter Filter) CommandExcerpt {
	return CommandExcerpt{excerpt: applyFilter(func() Source { return Command(value) }, filter)}
}

// Project combines a pre-filtered command with complete terminal
// streams, so that raw input need not survive until the process exits. It must
// receive reassembled original streams, not independent read pages. Unknown or
// incomplete capture never exposes a prefix or fallback error text.
func Project(in Capture, command CommandExcerpt, filter Filter, size Size) process.AuditDetails {
	commandExcerpt := command.excerpt
	if commandExcerpt.State == "" {
		commandExcerpt = empty("unavailable", "filter_unavailable")
	}
	var details process.AuditDetails
	if !in.Complete() {
		details = process.AuditDetails{
			Command: commandExcerpt,
			Stdout:  empty("unavailable", "source_incomplete"),
			Stderr:  empty("unavailable", "source_incomplete"),
		}
	} else {
		details = process.AuditDetails{
			Command: commandExcerpt,
			Stdout:  cleanBytes(in.Stdout, filter),
			Stderr:  cleanBytes(in.Stderr, filter),
		}
	}
	if !fits(details, size) {
		details = WithoutStreams(details)
		if !fits(details, size) {
			details = WithoutCommand(details)
		}
	}
	return details
}

func applyFilter(prepare func() Source, filter Filter) (out process.AuditExcerpt) {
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
	return Filtered(filtered)
}

func cleanBytes(value []byte, filter Filter) process.AuditExcerpt {
	return applyFilter(func() Source { return Stream(value) }, filter)
}

// An entry nobody can measure is over the limit.
func fits(details process.AuditDetails, size Size) bool {
	if size == nil {
		return false
	}
	n, err := size(details)
	return err == nil && Fits(n)
}

// Line is a bounded single line of the projected command for its owner.
func (e CommandExcerpt) Line() string {
	line := strings.Join(strings.Fields(e.excerpt.Text), " ")
	chars := []rune(line)
	if len(chars) > 400 {
		return string(chars[:399]) + "…"
	}
	return line
}
