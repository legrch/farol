//go:build darwin || linux

package recovery

import (
	"context"
	"fmt"
	"io"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	emptyrecovery "github.com/legrch/farol/apps/engine/modules/chat/app/services/recovery"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/limit"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/netgex/command"
)

// InspectPreparedName is the exact first argument of the prepared inspection.
const InspectPreparedName = "inspect-prepared-empty-recovery"

// NewInspectPrepared returns the inspect-prepared-empty-recovery command; see
// RunInspectPrepared.
func NewInspectPrepared(d Dependencies) command.Command {
	return command.Command{Name: InspectPreparedName, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return RunInspectPrepared(d, args, in, out, diagnostics)
	}}
}

// RunInspectPrepared is a private read-only diagnostic. The original
// publication identity is selected; --expected-build pins this observer and
// never replaces the original BuildID. Invalid flags, a root outside Dev or an
// invalid selection exit 2 silently. The observation is serialized only after
// every claim and final readback closed cleanly: a refusal exits 1 with
// PREPARED_EMPTY_INSPECTION_REFUSED, and an oversized or failed line exits 1
// with no diagnostic.
func RunInspectPrepared(d Dependencies, args []string, in io.Reader, out, diagnostics io.Writer) int {
	binding, ok := profile.ParseBinding(args, d.BuildID)
	if !ok || !(profile.ValidPath(binding.Root) && recovery.DevRoot(binding.Root)) {
		return 2
	}
	raw, err := limit.Read(in, 65536)
	var selection store.PreparedEmptyInput
	if err != nil || !decode(raw, &selection) || !selected(selection.Original) {
		return 2
	}
	selection.Original.Profile = recovery.RecoveryProfile(binding)
	ctx, cancel := context.WithDeadline(context.Background(), d.Now().Add(Timeout))
	defer cancel()
	var observed recovery.PreparedEmptyInspection
	_, err = d.InspectPrepared(ctx, emptyrecovery.InspectPreparedCommand{Input: selection, Visit: func(value recovery.PreparedEmptyInspection) error {
		observed = value
		return nil
	}})
	if err != nil || ctx.Err() != nil || observed.Schema != "farol-prepared-empty-inspection/1" {
		fmt.Fprintln(diagnostics, "PREPARED_EMPTY_INSPECTION_REFUSED")
		return 1
	}
	encoded, err := EncodeInspection(observed)
	if err != nil || len(encoded) > 8191 {
		return 1
	}
	encoded = append(encoded, '\n')
	n, err := out.Write(encoded)
	if err != nil || n != len(encoded) {
		return 1
	}
	return 0
}
