package recovery

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/recovery"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/command"
	"github.com/legrch/farol/pkg/limit"
	"github.com/legrch/farol/pkg/profile"
)

// InspectName is the exact first argument of the read-only inspection.
const InspectName = "inspect-empty-recovery"

// NewInspect returns the inspect-empty-recovery command; see RunInspect.
func NewInspect(d Dependencies) command.Command {
	return command.Command{Name: InspectName, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return RunInspect(d, args, in, out, diagnostics)
	}}
}

// retained is one retained mutation result of the inspection summary.
type retained struct {
	Key    string `json:"key"`
	SHA256 string `json:"sha256"`
}

// summary is the inspection's one output line. It never serializes the Head,
// the original receipt, file contents or scope paths; exact hashes and root
// identities bind the private owner diagnostic.
type summary struct {
	Schema             string     `json:"schema"`
	BuildID            string     `json:"inspectionBuildId"`
	ProfileID          string     `json:"profileId"`
	Scope              string     `json:"observedChatGeneration"`
	Head               string     `json:"chatHandoffSha256"`
	Lifecycle          string     `json:"chatLifecycleSha256"`
	Access             string     `json:"computerAccessSha256"`
	Steps              int        `json:"emptyHandoffSteps"`
	Retained           []retained `json:"retainedMutationResults"`
	RecoveryAuthorized bool       `json:"recoveryAuthorized"`
}

func project(buildID, profileID string, v store.EmptyRecoveryInspection) summary {
	observed := summary{Schema: "farol-empty-recovery-inspection/1", BuildID: buildID, ProfileID: profileID, Scope: v.Plan.Selection.Current.BackendGeneration, Head: hex.EncodeToString(v.Plan.Selection.HeadDigest[:]), Lifecycle: hex.EncodeToString(v.Plan.Selection.LifecycleDigest[:]), Access: hex.EncodeToString(v.Access.Digest[:]), Steps: v.HandoffSteps}
	if v.InterruptedRetained != nil {
		for _, r := range v.InterruptedRetained.Retained {
			observed.Retained = append(observed.Retained, retained{r.Key, r.SHA256})
		}
	} else if v.PreservedRetained != nil {
		for _, r := range v.PreservedRetained.Retained {
			observed.Retained = append(observed.Retained, retained{r.Key, r.SHA256})
		}
	} else if v.EmptyRetained != nil {
		observed.Retained = []retained{}
	} else {
		for _, r := range v.Retained.Retained {
			observed.Retained = append(observed.Retained, retained{r.Key, r.SHA256})
		}
	}
	return observed
}

// RunInspect is the separate diagnostic mode: no runtime, serve, provider or
// admission path. Its zero exit qualifies this observation only, never
// recovery. Invalid flags exit 2 with EMPTY_RECOVERY_INSPECTION_INPUT_INVALID;
// an invalid selection exits 2 silently. The summary line is written inside
// the held claims; a refused inspection or failed write exits 1 with
// EMPTY_RECOVERY_INSPECTION_REFUSED. Standard input is read to its end with no
// deadline, and the deadline starts after parsing.
func RunInspect(d Dependencies, args []string, in io.Reader, out, diagnostics io.Writer) int {
	binding, ok := profile.ParseBinding(args, d.BuildID)
	if !ok {
		fmt.Fprintln(diagnostics, "EMPTY_RECOVERY_INSPECTION_INPUT_INVALID")
		return 2
	}
	raw, err := limit.Read(in, 65536)
	var selection store.EmptyRecoveryInput
	if err != nil || !decode(raw, &selection) || !selected(selection) {
		return 2
	}
	selection.Profile = domainrecovery.RecoveryProfile(binding)
	ctx, cancel := context.WithDeadline(context.Background(), d.Now().Add(Timeout))
	defer cancel()
	_, err = d.Inspect(ctx, recovery.InspectCommand{Input: selection, Visit: func(v store.EmptyRecoveryInspection) error {
		return line(out, project(d.BuildID, binding.ProfileID, v))
	}})
	if err != nil || ctx.Err() != nil {
		fmt.Fprintln(diagnostics, "EMPTY_RECOVERY_INSPECTION_REFUSED")
		return 1
	}
	return 0
}
