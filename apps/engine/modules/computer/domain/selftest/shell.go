package selftest

import (
	"encoding/base64"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// ShellStarted is a started check process's handle.
type ShellStarted struct{ Handle string }

// ShellRead is one read of a check process from offset zero of each
// stream: exactly the facts a shell check classifies.
type ShellRead struct {
	Handle                                                                       string
	State                                                                        process.State
	RootState                                                                    process.RootState
	Supervisor                                                                   process.SupervisorState
	RootWaited                                                                   bool
	ExitCode                                                                     *int
	ExitSignal                                                                   int
	GroupCleanup, DescendantCleanup                                              process.Cleanup
	StdoutBase64, StderrBase64                                                   string
	StdoutOffset, StderrOffset, StdoutNext, StderrNext, StdoutBytes, StderrBytes uint64
	OutputLimitReached, OutputDrained, CancelRequested, TimedOut, AuthorityLost  bool
}

// ShellCancelled is a check process cancellation's acknowledgement.
type ShellCancelled struct{ Status process.CancelStatus }

// MatchesOutput requires the complete output of a successful quick or Git check.
func (out *ShellRead) MatchesOutput(git bool) bool {
	output, err := base64.StdEncoding.Strict().DecodeString(out.StdoutBase64)
	validOutput := !git && string(output) == "farol self-test\n" || git && validGitVersion(output)
	return err == nil && out.StdoutOffset == 0 && out.StdoutNext == uint64(len(output)) && out.StdoutBytes == out.StdoutNext &&
		out.StderrOffset == 0 && out.StderrNext == 0 && out.StderrBytes == 0 && out.StderrBase64 == "" &&
		out.ExitCode != nil && *out.ExitCode == 0 && validOutput
}

// validGitVersion reports Git availability output only; it does not
// establish repository or hook behavior.
func validGitVersion(output []byte) bool {
	if len(output) > 512 || !utf8.Valid(output) {
		return false
	}
	line := string(output)
	const prefix = "git version "
	if !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, "\n") || len(line) <= len(prefix)+1 || line[len(prefix)] < '0' || line[len(prefix)] > '9' {
		return false
	}
	for _, r := range strings.TrimSuffix(line, "\n") {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}
