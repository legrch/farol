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
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/command"
	"github.com/legrch/farol/pkg/pipe"
	"github.com/legrch/farol/pkg/profile"
)

// ObserveName is the exact first argument of the preserved-profile
// observation of a known scope.
const ObserveName = "observe-preserved-profile"

// NewObserve returns the observe-preserved-profile command; see RunObserve.
func NewObserve(d Dependencies) command.Command {
	return command.Command{Name: ObserveName, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return RunObserve(d, args, in, out, diagnostics)
	}}
}

// observation is the observation's one output line: the selection a later
// preparation must name, never recovery authority.
type observation struct {
	Schema             string                           `json:"schema"`
	BuildID            string                           `json:"buildId"`
	Selection          store.PreservedRecoverySelection `json:"selection"`
	RecoveryAuthorized bool                             `json:"recoveryAuthorized"`
}

// RunObserve is a read-only Dev entry, not preparation or current or process
// authority; the initiating owner must separately retain host, connector and
// process exclusion. It reads one selection line of a known scope with zero
// digests and writes the observed selection. See inspectPreserved.
func RunObserve(d Dependencies, args []string, in io.Reader, out, diagnostics io.Writer) int {
	return inspectPreserved(d, args, in, out, diagnostics, false)
}

// inspectPreserved runs the observation or the discovery. One original
// absolute budget starts at entry and bounds every phase and both stream
// directions. Invalid flags, a root outside the Dev namespace, a stream
// without deadlines or an invalid selection exit 2 silently. Pipe and socket
// files are duplicated; the command owns and closes only its duplicates. The
// line is written only after every claim has closed; any refusal, failed or
// short write, failed close or spent budget exits 1 with
// PRESERVED_PROFILE_OBSERVATION_UNCONFIRMED.
func inspectPreserved(d Dependencies, args []string, in io.Reader, out, diagnostics io.Writer, discover bool) (code int) {
	deadline := d.Now().Add(Timeout)
	defer func() {
		if code == 1 {
			fmt.Fprintln(diagnostics, "PRESERVED_PROFILE_OBSERVATION_UNCONFIRMED")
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
	raw, err := bufio.NewReaderSize(input, 65538).ReadSlice('\n')
	if ctx.Err() != nil {
		return 1
	}
	var selected store.PreservedRecoveryInput
	if err != nil || len(raw) > 65537 || !decode(raw, &selected) || selected.Profile != (recovery.RecoveryProfile{}) {
		return 2
	}
	selected.Profile = recovery.RecoveryProfile(binding)
	var reply observation
	// Publish only after repository visitors, physical rechecks and claim
	// closes return. The host must also observe original normal close, not
	// just a frame.
	visit := func(v store.PreservedRecoveryInspection) error {
		reply = observation{Schema: "farol-preserved-profile-inspection/1", BuildID: d.BuildID, Selection: v.Plan.Selection, RecoveryAuthorized: false}
		return nil
	}
	if discover {
		_, err = d.Discover(ctx, preservation.DiscoverQuery{Input: selected, Visit: visit})
	} else {
		_, err = d.Observe(ctx, preservation.ObserveQuery{Input: selected, Visit: visit})
	}
	if err != nil || ctx.Err() != nil || reply.Schema == "" {
		return 1
	}
	encoded, err := json.Marshal(reply)
	if err != nil || ctx.Err() != nil {
		return 1
	}
	encoded = append(encoded, '\n')
	n, err := output.Write(encoded)
	if err != nil || n != len(encoded) || ctx.Err() != nil {
		return 1
	}
	return 0
}
