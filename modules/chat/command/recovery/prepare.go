package recovery

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"time"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/app/services/emptyrecovery"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/transport/cli"
)

// PrepareName and PrepareInstalledName are the exact first arguments of the
// Dev and installed preparations.
const (
	PrepareName          = "prepare-empty-recovery"
	PrepareInstalledName = "prepare-installed-empty-recovery"
)

// NewPrepare returns the prepare-empty-recovery command; see RunPrepare.
func NewPrepare(d Dependencies) cli.Command {
	return cli.Command{Name: PrepareName, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return RunPrepare(d, args, in, out, diagnostics, false)
	}}
}

// NewPrepareInstalled returns the prepare-installed-empty-recovery command;
// see RunPrepare.
func NewPrepareInstalled(d Dependencies) cli.Command {
	return cli.Command{Name: PrepareInstalledName, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return RunPrepare(d, args, in, out, diagnostics, true)
	}}
}

// RunPrepare is trusted closed maintenance. No public runtime method exposes
// it, and the Dev and installed commands each confine the physical profile to
// their own namespace; neither substitutes for the other or grants runtime
// authority. The exact, independently verified native host owns the profile
// lease and process closure before it starts this child.
//
// The deadline starts at entry, before any parsing, and bounds both stream
// directions. Pipe and socket files are duplicated; the command owns and
// closes only its duplicates, and a failed close exits 1. Invalid flags, a
// stream without deadlines or an invalid selection exit 2 silently. The
// prepared publication is written, then the host's acknowledgement line is
// read; only that exact publication is acknowledged. A refused or unknown
// preparation exits 1 with EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN; a
// failed final acknowledgement line exits 1 with no diagnostic.
func RunPrepare(d Dependencies, args []string, in io.Reader, out, diagnostics io.Writer, installed bool) (code int) {
	deadline := d.Now().Add(Timeout)
	binding, ok := cli.Binding(args, d.BuildID)
	allowedRoot := profile.ValidPath(binding.Root) && recovery.DevRoot(binding.Root)
	if installed {
		allowedRoot = profile.ValidPath(binding.Root) && recovery.InstalledRoot(binding.Root)
	}
	if !ok || !allowedRoot {
		return 2
	}
	input, output, closeStreams, err := cli.DeadlineStreams(in, out)
	if err != nil {
		return 2
	}
	defer func() {
		if closeStreams() != nil {
			code = 1
		}
	}()
	in, out = input, output
	rd, readOK := in.(interface{ SetReadDeadline(time.Time) error })
	wd, writeOK := out.(interface{ SetWriteDeadline(time.Time) error })
	if !readOK || !writeOK || rd.SetReadDeadline(deadline) != nil || wd.SetWriteDeadline(deadline) != nil {
		return 2
	}
	reader := bufio.NewReaderSize(in, 65538)
	raw, err := reader.ReadSlice('\n')
	var selection port.EmptyRecoveryInput
	if err != nil || len(raw) > 65537 || !decode(raw, &selection) || !selected(selection) {
		return 2
	}
	mode := recovery.Admission{InstalledPreserved: selection.InstalledPreserved, InstalledEmpty: selection.InstalledEmpty, UnacknowledgedDev: selection.UnacknowledgedDev, Interrupted: selection.Interrupted != nil, Mutations: len(selection.Mutations)}
	if !mode.Prepares(installed) {
		return 2
	}
	selection.Profile = port.RecoveryProfile(binding)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	result, err := d.Prepare(ctx, emptyrecovery.PrepareCommand{Input: selection, Host: func(publication port.HandoffPublication) (port.HandoffPublication, error) {
		if err := line(out, struct {
			Schema      string                  `json:"schema"`
			BuildID     string                  `json:"buildId"`
			Publication port.HandoffPublication `json:"publication"`
		}{"farol-empty-recovery-prepared/1", d.BuildID, publication}); err != nil {
			return port.HandoffPublication{}, err
		}
		raw, err := reader.ReadSlice('\n')
		if err != nil || len(raw) > 4096 || ipc.ValidateJSON(raw) != nil {
			return port.HandoffPublication{}, handoff.Unknown
		}
		var response struct{ Publication port.HandoffPublication }
		if !ipc.CanonicalFields(raw, reflect.TypeOf(response)) || !ipc.ExactByteArrays(raw, reflect.TypeOf(response)) || !ipc.PresentFields(raw, reflect.TypeOf(response)) || json.Unmarshal(raw, &response) != nil || ctx.Err() != nil {
			return port.HandoffPublication{}, handoff.Unknown
		}
		return response.Publication, nil
	}})
	if err != nil || ctx.Err() != nil {
		fmt.Fprintln(diagnostics, "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN")
		return 1
	}
	if line(out, struct {
		Schema          string                       `json:"schema"`
		BuildID         string                       `json:"buildId"`
		Acknowledgement port.RecoveryAcknowledgement `json:"acknowledgement"`
	}{"farol-empty-recovery-acknowledged/1", d.BuildID, result.Acknowledgement}) != nil {
		return 1
	}
	return 0
}
