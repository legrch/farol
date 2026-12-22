package connector

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
	"github.com/legrch/farol/modules/computer/domain/authority"
	domain "github.com/legrch/farol/modules/computer/domain/connector"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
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
func ProcessOutcome(value any, err error) (*desktop.Outcome, error) {
	if err == nil {
		return desktop.Result(value, nil)
	}
	var failure *processct.Failure
	if errors.As(err, &failure) {
		status := "refused"
		if failure.Outcome == "outcome_unknown" {
			status = "unknown"
		}
		return &desktop.Outcome{Status: status, Code: failure.Code, NativeRefusalReason: processct.NativeRefusalReason(failure.Code, failure.NativeRefusalReason)}, nil
	}
	var local *processsvc.Failure
	if errors.As(err, &local) {
		status := "refused"
		if local.Unknown {
			status = "unknown"
		}
		return &desktop.Outcome{Status: status, Code: local.Code, NativeRefusalReason: processct.NativeRefusalReason(local.Code, string(local.NativeRefusalReason))}, nil
	}
	var denied *authority.Failure
	if errors.As(err, &denied) {
		return &desktop.Outcome{Status: "refused", Code: denied.Code}, nil
	}
	return &desktop.Outcome{Status: "unknown", Code: "PROCESS_OUTCOME_UNKNOWN"}, nil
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
		StdoutBase64: out.StdoutBase64, StderrBase64: out.StderrBase64, StdoutOffset: desktop.Decimal(out.StdoutOffset), StderrOffset: desktop.Decimal(out.StderrOffset),
		StdoutNext: desktop.Decimal(out.StdoutNext), StderrNext: desktop.Decimal(out.StderrNext), StdoutBytes: desktop.Decimal(out.StdoutBytes), StderrBytes: desktop.Decimal(out.StderrBytes),
		OutputLimitReached: out.OutputLimitReached, OutputDrained: out.OutputDrained, CancelRequested: out.CancelRequested, TimedOut: out.TimedOut, AuthorityLost: out.AuthorityLost}
	if out.Supervisor != "" {
		supervisor := string(out.Supervisor)
		result.SupervisorState = &supervisor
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
	if desktop.ValidateValue("ComputerConnectorProcessResult", result) != nil {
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
func (p Process) Methods() map[string]desktop.Method {
	if p.Select == nil || p.Connector == nil || p.Slot == nil || p.Check == nil {
		return nil
	}
	valid := func(r desktop.Request, name string, effect bool) bool {
		return (r.OperationID != "") == effect && len(r.Body) <= 512*1024 && ipc.ValidateJSON(r.Body) == nil && wire.Validate(name, r.Body) == nil
	}
	return map[string]desktop.Method{
		"computer.process.start": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			var in wire.ComputerConnectorProcessStart
			if !valid(r, "ComputerConnectorProcessStart", true) || json.Unmarshal(r.Body, &in) != nil || !authority.RelativeCwd(in.RelativeCwd) || strings.ContainsRune(in.Command, 0) {
				return desktop.InvalidRequest()
			}
			request := client.ShellInput{WorkspaceID: in.WorkspaceId, RelativeCwd: in.RelativeCwd, Command: in.Command, Write: in.Write}
			if in.Stdin != nil {
				request.Stdin = *in.Stdin
			}
			execution := ExecutionFromWire(in.Execution)
			started, err := p.Connector().Shell(ctx, processsvc.ShellCommand{Slot: p.Slot, OperationID: r.OperationID, CallID: in.CallId, Input: request, Select: p.Select,
				Confirm: func(ctx context.Context) error { return p.Check(ctx, execution) }})
			if err != nil {
				return ProcessOutcome(nil, processct.ConnectorFailure(err))
			}
			out := processct.Started(started.Response)
			if out == nil || out.OperationID != r.OperationID || !desktop.ValidID(out.Handle) {
				return ProcessOutcome(nil, unknown())
			}
			return ProcessOutcome(&wire.ComputerConnectorProcessStarted{Execution: ExecutionToWire(p.Slot.Execution()), CallId: in.CallId, OperationId: r.OperationID, Handle: out.Handle}, nil)
		}},
		"computer.process.read": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			var in wire.ComputerConnectorProcessRead
			if !valid(r, "ComputerConnectorProcessRead", false) || json.Unmarshal(r.Body, &in) != nil {
				return desktop.InvalidRequest()
			}
			stdout, stdoutOK := ProcessOffset(in.StdoutOffset)
			stderr, stderrOK := ProcessOffset(in.StderrOffset)
			if !stdoutOK || !stderrOK {
				return desktop.InvalidRequest()
			}
			if err := p.Check(ctx, ExecutionFromWire(in.Execution)); err != nil {
				return ProcessOutcome(nil, err)
			}
			read, err := p.Connector().Read(ctx, processsvc.ReadQuery{Slot: p.Slot, OperationID: in.OperationId,
				Request: processsvc.OutputCommand{Handle: in.Handle, StdoutOffset: stdout, StderrOffset: stderr}})
			if err != nil {
				return ProcessOutcome(nil, processct.ConnectorFailure(err))
			}
			result, err := ProcessResult(p.Slot.Execution(), in, processct.Observed(read.Response))
			return ProcessOutcome(result, err)
		}},
		"computer.process.cancel": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			var in wire.ComputerConnectorProcessCancel
			if !valid(r, "ComputerConnectorProcessCancel", true) || json.Unmarshal(r.Body, &in) != nil || r.OperationID == in.OperationId {
				return desktop.InvalidRequest()
			}
			if err := p.Check(ctx, ExecutionFromWire(in.Execution)); err != nil {
				return ProcessOutcome(nil, err)
			}
			out, err := p.Connector().Cancel(ctx, processsvc.CancelCommand{Slot: p.Slot, CancelOperationID: r.OperationID, OperationID: in.OperationId, Handle: in.Handle})
			if err != nil {
				return ProcessOutcome(nil, processct.ConnectorFailure(err))
			}
			return ProcessOutcome(&wire.ComputerConnectorProcessCancelled{Execution: ExecutionToWire(p.Slot.Execution()), CallId: in.CallId, OperationId: in.OperationId, Handle: in.Handle, CancelOperationId: r.OperationID, Status: string(processct.Cancelled(out.Response).Status)}, nil)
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
		return processsvc.ConnectorDependencies{Valid: desktop.ValidID}
	}
	view, err := w.Records.Processes()
	if err != nil {
		return processsvc.ConnectorDependencies{Valid: desktop.ValidID}
	}
	reservations, _ := w.Repository.(processsvc.Reservations)
	results, _ := w.Repository.(processsvc.StoredResults)
	publisher, _ := w.Repository.(processsvc.Publisher)
	id := c.Identify()
	return processsvc.ConnectorDependencies{Ledger: view, Claim: c.Claims,
		OwnerID: id.OwnerID, ComputerID: id.ComputerID, ProfileID: id.ProfileID,
		Reservations: reservations, Results: results, Publisher: publisher, Observe: c.Observe,
		Clock: c.Clock, Timers: systemclock.System{}, Gate: func() processsvc.Gate { return &sync.Mutex{} },
		Lifetime: c.Lifetime, Filter: c.AuditFilter, Codec: AuditCodec{}, Slots: c.auditSlots, Valid: desktop.ValidID, Retirement: processRetirement}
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

// ProcessAuditMethod is the host-pipe process audit of this connector.
func (c *Connector) ProcessAuditMethod() desktop.Method {
	return AuditMethod(c.Lifetime, c.ProcessConnector)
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

func (c *Connector) processMethods(slot *Slot, selectLaunch capability.ShellSelection) map[string]desktop.Method {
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
