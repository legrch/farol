package recovery

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/preservation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/command"
	"github.com/legrch/farol/pkg/pipe"
	"github.com/legrch/farol/pkg/profile"
)

// PreserveName is the exact first argument of the preserved-profile
// preparation.
const PreserveName = "prepare-preserved-recovery"

// NewPreserve returns the prepare-preserved-recovery command; see RunPreserve.
func NewPreserve(d Dependencies) command.Command {
	return command.Command{Name: PreserveName, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return RunPreserve(d, args, in, out, diagnostics)
	}}
}

// RunPreserve is trusted Dev-only maintenance, with no runtime, provider or
// terminal recorder. The initiating native host independently owns the
// promotion and connector fences, attestation and actual process closure;
// input and success grant none of them.
//
// One original absolute budget starts at entry and bounds every phase and
// both stream directions; no CLI or environment override exists. Invalid flags
// or a root outside the Dev namespace exit 2 silently. Pipe and socket files
// are duplicated; the command owns and closes only its duplicates, and a
// failed close, or a success whose budget is spent, exits 1. A stream without
// deadlines, an invalid selection or one whose owner bindings the host could
// not compare exactly exits 2 silently. The prepared publication is written,
// then the host's acknowledgement line is read; only that exact publication
// is acknowledged, and the acknowledgement line is written last. Every exit 1
// prints PRESERVED_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN, including a
// failed acknowledgement line after a durable acknowledgement.
func RunPreserve(d Dependencies, args []string, in io.Reader, out, diagnostics io.Writer) (code int) {
	deadline := d.Now().Add(Timeout)
	defer func() {
		if code == 1 {
			fmt.Fprintln(diagnostics, "PRESERVED_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN")
		}
	}()
	binding, ok := profile.ParseBinding(args, d.BuildID)
	if !ok || !(profile.ValidPath(binding.Root) && recovery.DevRoot(binding.Root)) {
		return 2
	}
	original, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	ctx, err := preservation.Bind(original, d.Now)
	if err != nil {
		return 1
	}
	input, output, closeStreams, err := pipe.DeadlineStreams(in, out)
	if err != nil {
		return 2
	}
	defer func() {
		if closeStreams() != nil || code == 0 && ctx.Err() != nil {
			code = 1
		}
	}()
	rd, readOK := input.(interface{ SetReadDeadline(time.Time) error })
	wd, writeOK := output.(interface{ SetWriteDeadline(time.Time) error })
	if !readOK || !writeOK || rd.SetReadDeadline(deadline) != nil || wd.SetWriteDeadline(deadline) != nil {
		return 2
	}
	reader := bufio.NewReaderSize(input, 65538)
	raw, err := reader.ReadSlice('\n')
	if ctx.Err() != nil {
		return 1
	}
	var selected store.PreservedRecoveryInput
	if err != nil || len(raw) > 65537 || !decode(raw, &selected) || selected.Profile != (recovery.RecoveryProfile{}) {
		return 2
	}
	if !bindingsMatch(ctx, raw, selected) {
		if ctx.Err() != nil {
			return 1
		}
		return 2
	}
	selected.Profile = recovery.RecoveryProfile(binding)
	result, err := d.Preserve(ctx, preservation.PreserveCommand{Input: selected, Host: func(publication handoff.Publication) (handoff.Publication, error) {
		if err := emit(ctx, output, struct {
			Schema      string              `json:"schema"`
			BuildID     string              `json:"buildId"`
			Publication handoff.Publication `json:"publication"`
		}{"farol-preserved-recovery-prepared/1", d.BuildID, publication}); err != nil {
			return handoff.Publication{}, err
		}
		// A fresh initiating-host frame for this exact whole publication, never
		// an ACK recovered from the original journals or inferred from a PID.
		acknowledged, err := acknowledge(reader)
		if err != nil || ctx.Err() != nil {
			return handoff.Publication{}, handoff.Unknown
		}
		return acknowledged, nil
	}})
	if err != nil || ctx.Err() != nil {
		return 1
	}
	if emit(ctx, output, struct {
		Schema          string                `json:"schema"`
		BuildID         string                `json:"buildId"`
		Acknowledgement acknowledgementRecord `json:"acknowledgement"`
	}{"farol-preserved-recovery-acknowledged/1", d.BuildID, acknowledgementRecord(result.Acknowledgement)}) != nil || ctx.Err() != nil {
		return 1
	}
	return 0
}

// emit writes value as one JSON line inside the budget: a spent budget
// before or after the write, a failed write or a short one is
// handoff.Unknown.
func emit(ctx context.Context, out io.Writer, value any) error {
	if ctx.Err() != nil {
		return handoff.Unknown
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	if ctx.Err() != nil {
		return handoff.Unknown
	}
	n, err := out.Write(encoded)
	if err != nil || n != len(encoded) || ctx.Err() != nil {
		return handoff.Unknown
	}
	return nil
}
