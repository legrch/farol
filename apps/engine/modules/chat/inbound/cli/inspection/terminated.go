package inspection

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/limit"
	"github.com/legrch/farol/pkg/pipe"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/netgex/command"
)

// TerminatedName is the exact first argument of the terminated-profile
// inspection.
const TerminatedName = "inspect-terminated-profile"

// TerminatedTimeout bounds the terminated-profile inspection.
const TerminatedTimeout = 5 * time.Second

// NewTerminated returns the inspect-terminated-profile command; see
// RunTerminated.
func NewTerminated(d Dependencies) command.Command {
	return command.Command{Name: TerminatedName, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return RunTerminated(d, args, in, out, diagnostics)
	}}
}

type retained struct {
	Key    string `json:"key"`
	SHA256 string `json:"sha256"`
}

// terminated is the inspection's one output line. It never serializes paths,
// private heads, original receipts, binding bodies or a proof.
type terminated struct {
	Schema             string     `json:"schema"`
	BuildID            string     `json:"inspectionBuildId"`
	ProfileID          string     `json:"profileId"`
	ProfileRoot        root       `json:"profileRoot"`
	ComputerRoot       root       `json:"computerRoot"`
	ChatRoot           root       `json:"chatRoot"`
	TaskRoot           root       `json:"taskRoot"`
	Generation         string     `json:"observedChatGeneration"`
	Handoff            string     `json:"chatHandoffSha256"`
	Lifecycle          string     `json:"chatLifecycleSha256"`
	Access             string     `json:"computerAccessSha256"`
	Results            string     `json:"emptyResultClaimSha256"`
	Steps              int        `json:"emptyHandoffSteps"`
	Retained           []retained `json:"retainedMutationResults"`
	RecoveryAuthorized bool       `json:"recoveryAuthorized"`
}

func projectTerminated(buildID string, binding recovery.RecoveryProfile, v recovery.TerminatedProfileInspection) terminated {
	value := terminated{
		Schema: "farol-terminated-profile-inspection/1", BuildID: buildID, ProfileID: binding.ProfileID,
		ProfileRoot:  physical(binding.Device, binding.Inode),
		ComputerRoot: physical(v.Computer.Device, v.Computer.Inode),
		ChatRoot:     physical(v.Chat.Device, v.Chat.Inode), TaskRoot: physical(v.Task.Device, v.Task.Inode),
		Generation: v.Scope.BackendGeneration, Handoff: hex.EncodeToString(v.HandoffDigest[:]),
		Lifecycle: hex.EncodeToString(v.LifecycleDigest[:]), Access: hex.EncodeToString(v.Access.Digest[:]),
		Results: hex.EncodeToString(v.ResultClaimDigest[:]), Steps: v.HandoffSteps,
	}
	for _, r := range v.Retained.Retained {
		value.Retained = append(value.Retained, retained{r.Key, r.SHA256})
	}
	return value
}

// RunTerminated is a private diagnostic over the read-only terminated-profile
// join. Trusted composition supplies independently retained original facts,
// never discovered identities; even terminal zero grants no host closure or
// restore authority. Invalid flags or input exit 2 with
// TERMINATED_PROFILE_INSPECTION_INPUT_INVALID; the deadline starts after
// parsing. The line is disclosed only after the original claims finished: a
// refusal, a late recheck or close error, or a second visit exits 1 with
// TERMINATED_PROFILE_INSPECTION_REFUSED. A line that does not encode exits 1
// silently; a failed or short write, or one that returns at or after the
// deadline, exits 1 with TERMINATED_PROFILE_INSPECTION_OUTPUT_UNCONFIRMED.
func RunTerminated(d Dependencies, args []string, in io.Reader, out io.Writer, diagnostics io.Writer) int {
	binding, ok := profile.ParseBinding(args, d.BuildID)
	if !ok || in == nil || out == nil || d.Terminated == nil || d.Admissible == nil {
		fmt.Fprintln(diagnostics, "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID")
		return 2
	}
	raw, err := limit.Read(in, 65536)
	var selected store.TerminatedProfileInput
	if err != nil || !ipc.Decode(raw, &selected) || selected.Profile != (recovery.RecoveryProfile{}) {
		fmt.Fprintln(diagnostics, "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID")
		return 2
	}
	profile := recovery.RecoveryProfile(binding)
	selected.Profile = profile
	if !d.Admissible(selected) {
		fmt.Fprintln(diagnostics, "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID")
		return 2
	}
	ctx, cancel := d.deadline(TerminatedTimeout)
	defer cancel()
	var observed *terminated
	calls := 0
	_, err = d.Terminated(ctx, inspection.TerminatedQuery{Input: selected, Visit: func(v recovery.TerminatedProfileInspection) error {
		calls++
		if calls != 1 || ctx.Err() != nil || late(ctx, d.Now) {
			return io.ErrUnexpectedEOF
		}
		value := projectTerminated(d.BuildID, profile, v)
		observed = &value
		return nil
	}})
	if err != nil || ctx.Err() != nil || late(ctx, d.Now) || calls != 1 || observed == nil {
		fmt.Fprintln(diagnostics, "TERMINATED_PROFILE_INSPECTION_REFUSED")
		return 1
	}
	encoded, err := json.Marshal(observed)
	if err != nil {
		return 1
	}
	if pipe.RawLine(out, encoded) != nil || late(ctx, d.Now) {
		fmt.Fprintln(diagnostics, "TERMINATED_PROFILE_INSPECTION_OUTPUT_UNCONFIRMED")
		return 1
	}
	return 0
}
