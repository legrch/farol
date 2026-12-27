package updater

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/legrch/netgex/command"

	"github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/install"
	domain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/pkg/pipe"
)

const (
	InstallationName = "apply-closed-release"

	installationUsage = "usage: farol-backend " + InstallationName + ` --input <absolute JSON file> --sha256 <its digest>

Replaces the installed Farol of this user with the package that holds this very
program. An open Farol gets one normal Quit. Farol is not started again.
Progress and one result go to stdout as JSON lines.
Exit codes: 0 replaced, 2 refused and unchanged, 3 unknown or not reported.
`

	installationInstalled = 0
	installationRefused   = 2
	installationUnknown   = 3

	// reportWait is how long a reader that stopped reading can hold the update up.
	reportWait = 5 * time.Second
)

// InstallationDependencies is one invocation from outside the application. Open
// reads the request file and Run owns everything that it names.
type InstallationDependencies struct {
	Open func(path, digest string) (domain.Installation, error)
	ID   func() string
	Run  func(context.Context, domain.Installation, delivery.ApplyCommand) (*delivery.ApplyResult, error)
}

// installationProgress says how far the update came. It is no result.
type installationProgress struct {
	Schema           string       `json:"schema"`
	Stage            domain.Stage `json:"stage"`
	RecoveryID       string       `json:"recoveryId,omitempty"`
	RecoveryLocation string       `json:"recoveryLocation,omitempty"`
}

// installationResult is the last line. The recovery members are there from
// `prepared` on: only then may something have been saved under that name.
type installationResult struct {
	Schema           string              `json:"schema"`
	Status           string              `json:"status"`
	Code             deliverydomain.Code `json:"code,omitempty"`
	OperationID      string              `json:"operationId,omitempty"`
	BuildID          string              `json:"buildId,omitempty"`
	ArtifactSHA256   string              `json:"artifactSha256,omitempty"`
	RecoveryID       string              `json:"recoveryId,omitempty"`
	RecoveryLocation string              `json:"recoveryLocation,omitempty"`
}

// NewInstallation replaces the installed application once. An unknown outcome is
// final for it: it repeats, repairs and cleans nothing.
func NewInstallation(d InstallationDependencies) command.Command {
	return command.Command{Name: InstallationName, Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		if len(args) == 1 && args[0] == "--help" {
			_, _ = io.WriteString(out, installationUsage)
			return installationInstalled
		}
		if len(args) != 4 || args[0] != "--input" || args[2] != "--sha256" || !install.HexString(args[3], 64) {
			_, _ = io.WriteString(diagnostics, installationUsage)
			return installationRefused
		}
		defer pipe.BrokenPipeIsAnError()()
		lines := &report{out: out, wait: reportWait}
		result := d.apply(args[1], args[3], lines)
		lines.write(result)
		switch {
		case lines.lost || result.Status == "unknown":
			return installationUnknown
		case result.Status == "refused":
			return installationRefused
		}
		return installationInstalled
	}}
}

func (d InstallationDependencies) apply(path, digest string, lines *report) (result installationResult) {
	result = installationResult{Schema: "farol.closed-update-result/2", Status: "unknown", Code: deliverydomain.SupervisorFailed}
	defer func() {
		// Whoever failed this way cannot say what it had done.
		if recover() != nil {
			result.Status, result.Code, result.OperationID = "unknown", deliverydomain.SupervisorFailed, ""
		}
	}()
	refused := func(err error) installationResult {
		var failure *deliverydomain.Failure
		result.Status, result.Code = "refused", deliverydomain.SupervisorFailed
		if errors.As(err, &failure) {
			result.Code = failure.Code
			if failure.Unknown {
				result.Status = "unknown"
			}
		}
		return result
	}
	ctx, cancel := context.WithTimeout(context.Background(), domain.PreflightBudget+domain.QuitWait+domain.EntryBudget)
	defer cancel()
	request, err := d.Open(path, digest)
	if err != nil {
		return refused(err)
	}
	result.BuildID, result.ArtifactSHA256 = request.Target.BuildID, request.Target.Digest
	recovery := d.ID()
	if !domain.ID(recovery) {
		return refused(nil)
	}
	got, err := d.Run(ctx, request, delivery.ApplyCommand{
		RecoveryID: recovery, Session: domain.RequestClosedUpdate(), Source: request.Source, Path: request.ArchivePath, Manifest: request.Manifest,
		Report: func(stage domain.Stage) {
			line := installationProgress{Schema: "farol.closed-update-progress/1", Stage: stage}
			if stage == domain.Prepared {
				result.RecoveryID, result.RecoveryLocation = recovery, request.RecoveryParent+"/"+domain.PairPrefix+recovery
				line.RecoveryID, line.RecoveryLocation = result.RecoveryID, result.RecoveryLocation
			}
			lines.write(line)
		},
	})
	if err != nil {
		return refused(err)
	}
	if got == nil || !request.Matches(got.Operation, got.Helper) || got.RecoveryID != recovery {
		return result
	}
	result.Status, result.Code, result.OperationID = "verified_closed", "", got.Operation.ID
	return result
}

// report writes JSON lines, each once. The first one that is not taken in time is
// the last one: the update goes on without a reader, and only its exit code says so.
type report struct {
	out  io.Writer
	wait time.Duration
	lost bool
}

func (r *report) write(value any) {
	if r.lost {
		return
	}
	line, err := json.Marshal(value)
	if err != nil {
		r.lost = true
		return
	}
	line = append(line, '\n')
	written := make(chan bool, 1)
	go func() {
		n, err := r.out.Write(line)
		written <- err == nil && n == len(line)
	}()
	timer := time.NewTimer(r.wait)
	defer timer.Stop()
	select {
	case ok := <-written:
		r.lost = !ok
	case <-timer.C:
		r.lost = true
	}
}
