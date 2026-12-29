package folder

import (
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func done() Outcome { return Outcome{Status: Done} }

func refused(code string) Outcome { return Outcome{Status: Refused, Code: code} }

func unknown(code string) Outcome { return Outcome{Status: Unknown, Code: code} }

// passed is the writer's own answer as this command's.
func passed(recorded connector.Recorded) Outcome {
	return Outcome{Status: recorded.Status, Code: recorded.Code}
}

// cause is the code a failed inspection or list is judged by.
func cause(err error) string {
	var failure *rules.Failure
	if errors.As(err, &failure) {
		return rules.Causes.Code(failure.Code)
	}
	return rules.CodeReadFailed
}

// disclosed is the code of a failed search or snapshot: only a refusal names
// its own.
func disclosed(err error) string {
	var failure *rules.Failure
	if errors.As(err, &failure) && !failure.Unknown {
		return failure.Code
	}
	return rules.CodeReadFailed
}

// moment is a time as the settings file spells it.
func moment(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000Z") }
