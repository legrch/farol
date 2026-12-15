package boot

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"time"

	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/limit"
	"github.com/legrch/farol/transport/cli"
)

// This separate diagnostic mode has no NativeRuntime/serve/provider/admission
// path. Its terminal zero qualifies this observation only, never recovery.
func runEmptyRecoveryInspection(args []string, in io.Reader, out io.Writer, diagnostics io.Writer) int {
	binding, ok := cli.Binding(args, BuildID)
	if !ok {
		fmt.Fprintln(diagnostics, "EMPTY_RECOVERY_INSPECTION_INPUT_INVALID")
		return 2
	}
	raw, err := limit.Read(in, 65536)
	if err != nil || ipc.ValidateJSON(raw) != nil || !ipc.CanonicalFields(raw, reflect.TypeFor[emptyRecoveryInspectionInput]()) {
		return 2
	}
	var selected emptyRecoveryInspectionInput
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&selected) != nil || d.Decode(new(any)) != io.EOF || selected.Profile != (ProfileBinding{}) {
		return 2
	}
	selected.Profile = binding
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = inspectEmptyRecovery(ctx, selected, func(v emptyRecoveryInspection) error {
		// Do not serialize the Head, original receipt, file contents or scope
		// paths. Exact hashes/root identities bind the private owner diagnostic.
		type retained struct {
			Key    string `json:"key"`
			SHA256 string `json:"sha256"`
		}
		observed := struct {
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
		}{Schema: "farol-empty-recovery-inspection/1", BuildID: BuildID, ProfileID: binding.ProfileID, Scope: v.Plan.Selection.Current.BackendGeneration, Head: hex.EncodeToString(v.Plan.Selection.HeadDigest[:]), Lifecycle: hex.EncodeToString(v.Plan.Selection.LifecycleDigest[:]), Access: hex.EncodeToString(v.Access.Digest[:]), Steps: v.HandoffSteps}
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
		encoded, err := json.Marshal(observed)
		if err != nil {
			return err
		}
		encoded = append(encoded, '\n')
		n, err := out.Write(encoded)
		if err == nil && n != len(encoded) {
			err = io.ErrShortWrite
		}
		return err
	})
	if err != nil || ctx.Err() != nil {
		fmt.Fprintln(diagnostics, "EMPTY_RECOVERY_INSPECTION_REFUSED")
		return 1
	}
	return 0
}
