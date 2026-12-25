package connector

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	processct "github.com/legrch/farol/apps/engine/modules/computer/contracts/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// Process is the connector process socket methods of one live slot.
type Process struct {
	// Connector returns the process operations over the root's current
	// state; it is called once per request.
	Connector func() *processsvc.Connector
	Slot      capability.Slot
	// Check confirms that a request's execution still names the live slot.
	Check func(context.Context, domain.Execution) error
	// Select is the qualified shell producer.
	Select capability.ShellSelection
}

func unknown() error {
	return &processct.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Outcome: "outcome_unknown", Retry: "never"}
}

// ProcessOutcome maps one connector process result or error to its outcome.
// A contract or process Failure keeps its code, status and native refusal
// reason; an authority refusal keeps its code; anything else is unknown.
func ProcessOutcome(value any, err error) (*envelope.Outcome, error) {
	if err == nil {
		return envelope.Result(value, nil)
	}
	var failure *processct.Failure
	if errors.As(err, &failure) {
		status := "refused"
		if failure.Outcome == "outcome_unknown" {
			status = "unknown"
		}
		return &envelope.Outcome{Status: status, Code: failure.Code, NativeRefusalReason: processct.NativeRefusalReason(failure.Code, failure.NativeRefusalReason)}, nil
	}
	var local *processsvc.Failure
	if errors.As(err, &local) {
		status := "refused"
		if local.Unknown {
			status = "unknown"
		}
		return &envelope.Outcome{Status: status, Code: local.Code, NativeRefusalReason: processct.NativeRefusalReason(local.Code, string(local.NativeRefusalReason))}, nil
	}
	var denied *authority.Failure
	if errors.As(err, &denied) {
		return &envelope.Outcome{Status: "refused", Code: denied.Code}, nil
	}
	return &envelope.Outcome{Status: "unknown", Code: "PROCESS_OUTCOME_UNKNOWN"}, nil
}

// ProcessResult is one read's wire result under the slot's current
// execution. A window that does not match the request, or facts that
// contradict each other, are an unknown outcome.
func ProcessResult(execution domain.Execution, in wire.ComputerConnectorProcessRead, out *processct.ReadResponse) (*wire.ComputerConnectorProcessResult, error) {
	invalid := func() (*wire.ComputerConnectorProcessResult, error) { return nil, unknown() }
	if out == nil || out.Handle != in.Handle || out.StdoutOffset != mustProcessOffset(in.StdoutOffset) || out.StderrOffset != mustProcessOffset(in.StderrOffset) ||
		out.StdoutBytes > processsvc.MaximumOutput || out.StderrBytes > processsvc.MaximumOutput || out.StdoutBytes+out.StderrBytes > processsvc.MaximumOutput || out.ExitSignal < 0 || out.ExitSignal > 128 {
		return invalid()
	}
	page := func(encoded string, offset, next, total uint64) bool {
		bytes, err := base64.StdEncoding.Strict().DecodeString(encoded)
		return err == nil && base64.StdEncoding.EncodeToString(bytes) == encoded && len(bytes) <= processsvc.WindowBytes && next == offset+uint64(len(bytes)) && next <= total
	}
	if !page(out.StdoutBase64, out.StdoutOffset, out.StdoutNext, out.StdoutBytes) || !page(out.StderrBase64, out.StderrOffset, out.StderrNext, out.StderrBytes) {
		return invalid()
	}
	result := &wire.ComputerConnectorProcessResult{Execution: ExecutionToWire(execution), CallId: in.CallId, OperationId: in.OperationId, Handle: in.Handle,
		State: string(out.State), RootState: string(out.RootState), RootWaited: out.RootWaited, ExitSignal: uint32(out.ExitSignal),
		GroupCleanup: string(out.GroupCleanup), DescendantCleanup: string(out.DescendantCleanup),
		StdoutBase64: out.StdoutBase64, StderrBase64: out.StderrBase64, StdoutOffset: envelope.Decimal(out.StdoutOffset), StderrOffset: envelope.Decimal(out.StderrOffset),
		StdoutNext: envelope.Decimal(out.StdoutNext), StderrNext: envelope.Decimal(out.StderrNext), StdoutBytes: envelope.Decimal(out.StdoutBytes), StderrBytes: envelope.Decimal(out.StderrBytes),
		OutputLimitReached: out.OutputLimitReached, OutputDrained: out.OutputDrained, CancelRequested: out.CancelRequested, TimedOut: out.TimedOut, AuthorityLost: out.AuthorityLost}
	if out.Supervisor != "" {
		supervisor := string(out.Supervisor)
		result.SupervisorState = &supervisor
	}
	if out.EndedLeftRunning {
		result.EndedLeftRunning = &out.EndedLeftRunning
	}
	if out.Supervisor == processct.SupervisorExited && (out.RootState != processct.RootExited || !out.RootWaited || !out.OutputDrained) {
		return invalid()
	}
	if out.State != processct.Unknown && out.Supervisor == processct.SupervisorUnknown {
		return invalid()
	}
	// Root exit can precede the original supervisor Wait. Preserve that live
	// observation without promoting its independent, unverified cleanup facts.
	supervisorPending := out.RootState == processct.RootExited && out.Supervisor == processct.SupervisorRunning
	if out.State == processct.Running && !supervisorPending && (out.GroupCleanup == processct.CleanupUnverified || out.DescendantCleanup == processct.CleanupUnverified) {
		return invalid()
	}
	if out.ExitCode != nil {
		if *out.ExitCode < 0 || *out.ExitCode > 255 {
			return invalid()
		}
		code := uint32(*out.ExitCode)
		result.ExitCode = &code
	}
	if out.RootState == processct.RootRunning {
		if out.RootWaited || out.ExitCode != nil || out.ExitSignal != 0 || out.GroupCleanup == processct.CleanupConfirmed || out.DescendantCleanup == processct.CleanupConfirmed || (out.State == processct.Terminal || out.State == processct.Exited) {
			return invalid()
		}
	} else if out.RootState == processct.RootExited {
		if !out.RootWaited || (out.ExitCode == nil) == (out.ExitSignal == 0) || out.GroupCleanup == processct.CleanupPending || out.DescendantCleanup == processct.CleanupPending || (out.State == processct.Running && !supervisorPending) {
			return invalid()
		}
	}
	if out.State == processct.Terminal && (out.Supervisor == processct.SupervisorRunning || out.GroupCleanup != processct.CleanupConfirmed || out.DescendantCleanup != processct.CleanupConfirmed || !out.OutputDrained) {
		return invalid()
	}
	if out.State == processct.Exited && (out.RootState != processct.RootExited || out.Supervisor != processct.SupervisorExited || !out.OutputDrained ||
		(out.GroupCleanup != processct.CleanupUnverified && out.DescendantCleanup != processct.CleanupUnverified)) {
		return invalid()
	}
	if envelope.ValidateValue("ComputerConnectorProcessResult", result) != nil {
		return invalid()
	}
	return result, nil
}

// ProcessOffset is one canonical decimal output offset within the output limit.
func ProcessOffset(value string) (uint64, bool) {
	n, err := strconv.ParseUint(value, 10, 64)
	return n, err == nil && strconv.FormatUint(n, 10) == value && n <= processsvc.MaximumOutput
}
func mustProcessOffset(value string) uint64 { n, _ := ProcessOffset(value); return n }

// Methods is the start, read and cancel methods, or nil without a producer.
func (p Process) Methods() map[string]envelope.Method {
	if p.Select == nil || p.Connector == nil || p.Slot == nil || p.Check == nil {
		return nil
	}
	valid := func(r envelope.Request, name string, effect bool) bool {
		return (r.OperationID != "") == effect && len(r.Body) <= 512*1024 && ipc.ValidateJSON(r.Body) == nil && wire.Validate(name, r.Body) == nil
	}
	return map[string]envelope.Method{
		"computer.process.start": {Concurrent: true, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			var in wire.ComputerConnectorProcessStart
			if !valid(r, "ComputerConnectorProcessStart", true) || json.Unmarshal(r.Body, &in) != nil || !authority.RelativeCwd(in.RelativeCwd) || strings.ContainsRune(in.Command, 0) {
				return envelope.InvalidRequest()
			}
			request := client.ShellInput{WorkspaceID: in.WorkspaceId, RelativeCwd: in.RelativeCwd, Command: in.Command, Write: in.Write}
			if in.Stdin != nil {
				request.Stdin = *in.Stdin
			}
			execution := ExecutionFromWire(in.Execution)
			out, err := processct.ConnectorShell(p.Connector().Shell(ctx, processsvc.ShellCommand{Slot: p.Slot, OperationID: r.OperationID, CallID: in.CallId, Input: request, Select: p.Select,
				Confirm: func(ctx context.Context) error { return p.Check(ctx, execution) }}))
			if err != nil {
				return ProcessOutcome(nil, err)
			}
			if out == nil || out.OperationID != r.OperationID || !envelope.ValidID(out.Handle) {
				return ProcessOutcome(nil, unknown())
			}
			return ProcessOutcome(&wire.ComputerConnectorProcessStarted{Execution: ExecutionToWire(p.Slot.Execution()), CallId: in.CallId, OperationId: r.OperationID, Handle: out.Handle}, nil)
		}},
		"computer.process.read": {Concurrent: true, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			var in wire.ComputerConnectorProcessRead
			if !valid(r, "ComputerConnectorProcessRead", false) || json.Unmarshal(r.Body, &in) != nil {
				return envelope.InvalidRequest()
			}
			stdout, stdoutOK := ProcessOffset(in.StdoutOffset)
			stderr, stderrOK := ProcessOffset(in.StderrOffset)
			if !stdoutOK || !stderrOK {
				return envelope.InvalidRequest()
			}
			if err := p.Check(ctx, ExecutionFromWire(in.Execution)); err != nil {
				return ProcessOutcome(nil, err)
			}
			read, err := processct.ConnectorRead(p.Connector().Read(ctx, processsvc.ReadQuery{Slot: p.Slot, OperationID: in.OperationId,
				Request: processsvc.OutputCommand{Handle: in.Handle, StdoutOffset: stdout, StderrOffset: stderr}}))
			if err != nil {
				return ProcessOutcome(nil, err)
			}
			result, err := ProcessResult(p.Slot.Execution(), in, read)
			return ProcessOutcome(result, err)
		}},
		"computer.process.cancel": {Concurrent: true, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			var in wire.ComputerConnectorProcessCancel
			if !valid(r, "ComputerConnectorProcessCancel", true) || json.Unmarshal(r.Body, &in) != nil || r.OperationID == in.OperationId {
				return envelope.InvalidRequest()
			}
			if err := p.Check(ctx, ExecutionFromWire(in.Execution)); err != nil {
				return ProcessOutcome(nil, err)
			}
			out, err := processct.ConnectorCancel(p.Connector().Cancel(ctx, processsvc.CancelCommand{Slot: p.Slot, CancelOperationID: r.OperationID, OperationID: in.OperationId, Handle: in.Handle}))
			if err != nil {
				return ProcessOutcome(nil, err)
			}
			return ProcessOutcome(&wire.ComputerConnectorProcessCancelled{Execution: ExecutionToWire(p.Slot.Execution()), CallId: in.CallId, OperationId: in.OperationId, Handle: in.Handle, CancelOperationId: r.OperationID, Status: string(out.Status)}, nil)
		}},
	}
}

// ProcessConnector is the connector process operations over the root's current
// state.
func (c *Connector) ProcessConnector() *processsvc.Connector {
	return processsvc.NewConnector(c.processDependencies())
}

// processDependencies reads the root's current state. Without a ledger the
// operations refuse, and a drain has nothing to do. A ledger of another root
// still answers for the attempts it holds.
func (c *Connector) processDependencies() processsvc.ConnectorDependencies {
	w := c.writer()
	if w.Records == nil {
		return processsvc.ConnectorDependencies{Valid: envelope.ValidID}
	}
	view, err := w.Records.Processes()
	if err != nil {
		return processsvc.ConnectorDependencies{Valid: envelope.ValidID}
	}
	reservations, _ := w.Repository.(processsvc.Reservations)
	results, _ := w.Repository.(processsvc.StoredResults)
	publisher, _ := w.Repository.(processsvc.Publisher)
	outputs, _ := w.Repository.(processsvc.StoredOutput)
	id := c.Identify()
	return processsvc.ConnectorDependencies{Ledger: view, Claim: c.Claims,
		OwnerID: id.OwnerID, ComputerID: id.ComputerID, ProfileID: id.ProfileID,
		Reservations: reservations, Results: results, Outputs: outputs, Publisher: publisher, Observe: c.Observe,
		Clock: c.Clock, Timers: systemclock.System{}, Gate: func() processsvc.Gate { return &sync.Mutex{} },
		Lifetime: c.Lifetime, Filter: c.AuditFilter, Codec: AuditCodec{}, Slots: c.auditSlots, Valid: envelope.ValidID, Retirement: processRetirement}
}

// processRetirement is the refusal a failed process drain leaves on the ledger.
func processRetirement() error {
	return &mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}
}

// DrainProcesses drains the connector process operations for a native
// retirement. Without a mutation owner there is nothing to drain; an owner
// whose ledger cannot be read may still hold attempts, so it is unknown.
func (c *Connector) DrainProcesses(ctx context.Context) error {
	if w := c.writer(); w.Records != nil {
		if _, err := w.Records.Processes(); err != nil {
			return processRetirement()
		}
	}
	_, err := c.ProcessConnector().Drain(ctx, processsvc.DrainCommand{})
	return err
}

// CommandsEnded reports whether every command of the connector has ended, and
// waits for it within the given time. Commands that nobody can count have not.
func (c *Connector) CommandsEnded(ctx context.Context, within time.Duration) bool {
	if w := c.writer(); w.Records != nil {
		if _, err := w.Records.Processes(); err != nil {
			return false
		}
	}
	bounded, done := context.WithTimeout(ctx, within)
	defer done()
	ended, err := c.ProcessConnector().Ended(bounded, processsvc.EndedQuery{Wait: within > 0})
	return err == nil && ended.Ended
}

// SelectShell answers a producer's contract refusals in process terms.
func SelectShell(selectLaunch capability.ShellSelection) capability.ShellSelection {
	if selectLaunch == nil {
		return nil
	}
	return func(ctx context.Context, lease capability.Execution, in client.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		prepared, workspace, err := selectLaunch(ctx, lease, in)
		return prepared, workspace, processct.ServiceFailure(err)
	}
}

func (c *Connector) processMethods(slot *Slot, selectLaunch capability.ShellSelection) map[string]envelope.Method {
	return Process{Connector: c.ProcessConnector, Slot: c.SlotPort(slot), Select: SelectShell(selectLaunch),
		Check: func(ctx context.Context, current domain.Execution) error {
			return c.CheckMutationSlot(ctx, slot, current)
		}}.Methods()
}

// Observer observes the physical workspace of one original seal through the
// native observer open builds over that workspace's identity.
func Observer[W processsvc.ObservationWorkspace](open func(processsvc.ObservedWorkspace) (W, error)) func(processsvc.Seal) (processsvc.ObservationWorkspace, error) {
	return func(seal processsvc.Seal) (processsvc.ObservationWorkspace, error) {
		return open(processsvc.ObservedWorkspace{WorkspaceID: seal.WorkspaceID, Root: seal.Root, RootIdentity: seal.RootIdentity})
	}
}
