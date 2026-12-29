package delivery

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/check"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// LaunchCommand hands the exact preparation to the helper. Desktop is the process
// that the helper waits for. Quit leaves Farol closed after the installation;
// otherwise the helper starts it again, with Presentation if there is one. Until
// ends every step, whatever the context says, except for taking back a dispatch
// that no process ever got. Image is the private one of the
// running build, whose engine becomes the helper.
type LaunchCommand struct {
	UnprepareCommand
	Image        delivery.Image
	Desktop      release.HelperSelfIdentity
	Quit         bool
	Presentation string
	Until        time.Time
}

// LaunchResult is the end of the one attempt. Record is the digest of the record
// that offers the update again, for Blocked only. Reason is a diagnostic word.
type LaunchResult struct {
	Outcome LaunchOutcome
	Code    delivery.Code
	Reason  string
	Record  string
}

// Launch starts the installer helper for a normal Restart or Quit, once. One claim
// on the update folders lasts from the dispatch to the answer. Whoever stops
// waiting for it, and the end of this process too, leaves a started helper alone:
// it either never got its request and exits, or it installs and the next start of
// Farol settles what the records say.
func (s *Service) Launch(ctx context.Context, cmd LaunchCommand) (*LaunchResult, error) {
	lost := &LaunchResult{Outcome: Unknown, Code: delivery.StagingUnknown}
	if ctx == nil || cmd.Until.IsZero() || s.Image == nil || !s.Live.complete() || !cmd.sound() {
		return lost, nil
	}
	// What was observed is still written after the caller left, within Until.
	kept := context.WithoutCancel(ctx)
	settling, done := s.Live.Clock.Effective(kept, kept, cmd.Until)
	defer done()
	active, stop := s.Live.Clock.Effective(ctx, ctx, cmd.Until)
	defer stop()
	leave, err := s.enter(active, cmd.Root)
	if err != nil {
		return lost, nil
	}
	defer leave()
	s.Image.Select(cmd.Image)
	intent, err := s.dispatchOwned(active, DispatchIntentCommand(cmd.UnprepareCommand))
	if err == nil {
		l := launching{service: s, cmd: cmd, active: active, settling: settling, operation: intent.operation, staged: intent.staged, record: intent.Record}
		lost = l.run()
	}
	if lost.Outcome == Unknown && cmd.Quit && settling.Err() != nil {
		lost.Code = settled.QuitUnknown
	}
	return lost, nil
}

const (
	// refusedExitBound is how long the exit of a helper that refused is waited for.
	refusedExitBound = 3 * time.Second
	// lateWithdrawal is how long a dispatch without a process is still taken back
	// after the launch ran out of time. It is less than what the desktop's
	// connection leaves for its work to stop.
	lateWithdrawal = 4 * time.Second
	// predecessorWait is how many seconds the helper waits for the desktop to quit.
	predecessorWait = 120
	// presentedAside is the only presentation of the desktop that is started again.
	presentedAside = "sidecar-only"
)

// Live is what one launch of the installer helper works with. Process gives a new
// single attempt for each launch.
type Live struct {
	Process   func() client.LiveProcess
	Protocols capability.LiveProtocols
	Encode    func(release.HelperRequest) ([]byte, error)
	Account   client.HelperAccount
	Lifetime  client.HelperLifetime
	Clock     client.UpdaterClock
}

func (l Live) complete() bool {
	return l.Process != nil && l.Protocols != nil && l.Encode != nil && l.Account != nil && l.Clock != nil
}

func (c LaunchCommand) sound() bool {
	return c.Desktop.PID > 1 && c.Desktop.PID <= 2147483647 && check.Fits(c.Desktop.ProcessStart, 1, 128) &&
		(c.Presentation == "" || c.Presentation == presentedAside && !c.Quit)
}

// LaunchOutcome is what the desktop may do now.
type LaunchOutcome string

// Accepted lets the desktop quit: the helper waits for it. Blocked proves that
// nothing was changed and that the preparation is withdrawn, so that admission may
// be released once. Unknown, also the zero value's meaning, releases nothing.
const (
	Accepted LaunchOutcome = "accepted"
	Blocked  LaunchOutcome = "blocked"
	Unknown  LaunchOutcome = "unknown"
)

// launching is one launch behind its durable dispatch.
type launching struct {
	service   *Service
	cmd       LaunchCommand
	active    context.Context
	settling  context.Context
	operation release.Operation
	staged    delivery.Identity
	record    string
	pid       int64
}

func unknownLaunch(code delivery.Code, reason string) *LaunchResult {
	return &LaunchResult{Outcome: Unknown, Code: code, Reason: reason}
}

func (l *launching) run() *LaunchResult {
	live := l.service.Live
	request, input, protocol, refused := l.prepare()
	if refused != nil {
		return l.withdraw(refused.Launch(l.operation.ID))
	}
	process := live.Process()
	if process == nil {
		return l.withdraw((&updater.NotStarted{Reason: "helper_preflight_failed"}).Launch(l.operation.ID))
	}
	defer func() { _ = process.Close() }()
	var helper release.HelperSelfIdentity
	ack, err := process.Exchange(l.active, input, l.operation.Source, func(ctx context.Context) error {
		// Measuring the image of the helper took time.
		return l.confirm(ctx, release.HelperSelfIdentity{})
	}, func(pid int64) error {
		// Written although the caller may just have left: only a named helper
		// can be told apart from one that is still at work.
		l.pid = pid
		return l.keep(l.settling, release.HelperSelfIdentity{PID: pid})
	}, func(ctx context.Context, child release.HelperSelfIdentity) error {
		helper = child
		if child.PID != l.pid || child.ProcessStart == "" {
			return delivery.Uncertain(settled.HandoffUnknown)
		}
		if err := l.keep(ctx, child); err != nil {
			return err
		}
		if err := live.Lifetime.Retain(ctx, request, child); err != nil {
			return err
		}
		return l.confirm(ctx, child)
	})
	var never *updater.NotStarted
	if errors.As(err, &never) && l.pid == 0 {
		return l.withdraw(never.Launch(l.operation.ID))
	}
	if err != nil || helper.PID <= 1 {
		return unknownLaunch(settled.HandoffUnknown, "")
	}
	code, err := protocol.ConfirmLive(l.settling, ack)
	if err != nil {
		return unknownLaunch(settled.HandoffUnknown, "")
	}
	pid := int(helper.PID)
	seen := updater.Launch{OperationID: l.operation.ID, Status: "ready", PID: &pid, Correlated: true, Phase: updater.WaitingForExit}
	if code == "" {
		if seen.Decide() == updater.MayQuit {
			return &LaunchResult{Outcome: Accepted}
		}
		return unknownLaunch(settled.HandoffUnknown, "")
	}
	seen.Status, seen.Phase, seen.Reason = "refused", updater.RefusedPhase, code
	seen.Exit = l.exit(process, protocol, helper, code)
	return l.withdraw(seen)
}

// prepare freezes the request. A refusal here comes before any process.
func (l *launching) prepare() (request release.HelperRequest, input []byte, protocol capability.LiveProtocol, refused *updater.NotStarted) {
	live, op := l.service.Live, l.operation
	never := func(reason string) (release.HelperRequest, []byte, capability.LiveProtocol, *updater.NotStarted) {
		return release.HelperRequest{}, nil, nil, &updater.NotStarted{Reason: reason}
	}
	if live.Lifetime == nil || !live.Lifetime.Available() {
		return never("helper_lifetime_unavailable")
	}
	home, err := live.Account.Home(l.active)
	if err != nil || home == "" {
		return never("owner_home_invalid")
	}
	location, ok := locationOf(l.cmd.Slot, home)
	if !ok {
		return never("helper_preflight_failed")
	}
	request = release.HelperRequest{
		Schema: "farol.installed-update/1", Action: "apply", Home: home, InstallLocation: &location,
		OperationID: op.ID, Source: release.HelperBuild(op.Source), Target: release.HelperBuild(op.Target),
		Drain: release.HelperDrain{Status: "reconciled", AcceptedSource: op.Source.BuildID, AcceptedTarget: op.Target.BuildID},
		PID:   l.cmd.Desktop.PID, ProcessStart: l.cmd.Desktop.ProcessStart, WaitSeconds: predecessorWait, Relaunch: !l.cmd.Quit,
		StagedIdentity: release.HelperIdentity{Device: l.staged.Device, Inode: l.staged.Inode}, StagedBirth: l.staged.Birth,
	}
	if l.cmd.Presentation != "" {
		presentation := l.cmd.Presentation
		request.RelaunchPresentation = &presentation
	}
	// The encoder and the parser of the helper itself have to agree with it.
	input, err = live.Encode(request)
	if err != nil {
		return never("helper_preflight_failed")
	}
	protocol, err = live.Protocols.BindLive(l.settling, input)
	if err != nil || protocol == nil {
		return never("helper_preflight_failed")
	}
	parsed, err := protocol.Request(l.settling)
	if err != nil || !sameLiveRequest(parsed, request) {
		return never("helper_preflight_failed")
	}
	return request, input, protocol, nil
}

func sameLiveRequest(got, expected release.HelperRequest) bool {
	if got.InstallLocation == nil || *got.InstallLocation != *expected.InstallLocation ||
		(got.RelaunchPresentation == nil) != (expected.RelaunchPresentation == nil) ||
		got.RelaunchPresentation != nil && *got.RelaunchPresentation != *expected.RelaunchPresentation {
		return false
	}
	got.InstallLocation, got.RelaunchPresentation = expected.InstallLocation, expected.RelaunchPresentation
	return got == expected
}

// last names the record that this launch wrote last.
func (l *launching) last() UnprepareCommand {
	command := l.cmd.UnprepareCommand
	command.Record = l.record
	return command
}

func (l *launching) keep(ctx context.Context, child release.HelperSelfIdentity) error {
	result, err := l.service.recordOwned(ctx, RecordSpawnCommand{UnprepareCommand: l.last(), PID: child.PID, ProcessStart: child.ProcessStart}, nil)
	if err != nil {
		return err
	}
	l.record = result.Record
	return nil
}

// confirm is the last look before the start, when child is still zero, and again
// before the request.
func (l *launching) confirm(ctx context.Context, child release.HelperSelfIdentity) error {
	s, unknown := l.service, delivery.Uncertain(settled.PreparationUnknown)
	at, err := s.dispatched(l.last())
	if err != nil {
		return err
	}
	var recorded release.HelperSelfIdentity
	if h := at.kept.Helper; h != nil {
		recorded = release.HelperSelfIdentity{PID: h.PID, ProcessStart: h.ProcessStart}
	}
	if *at.kept.Operation != l.operation || *at.kept.Staged != l.staged || recorded != child || at.kept.Named != (child.PID != 0) {
		return unknown
	}
	if pending, err := s.Updates.Restore(at.Root); err != nil || pending != nil || s.journaled(at.Root, l.operation) ||
		!s.Updates.Staged(at.Root, l.operation, at.Slot == sharedSlot, l.staged, settled.BeforeDispatch) ||
		!s.owner.Current(s.priorRoot()) || ctx.Err() != nil {
		return unknown
	}
	return nil
}

// exit is the end of the helper that refused, or nil without a proof of it.
func (l *launching) exit(process client.LiveProcess, protocol capability.LiveProtocol, helper release.HelperSelfIdentity, code string) *updater.LaunchExit {
	clock := l.service.Live.Clock
	bounded, done := clock.Effective(l.settling, l.settling, clock.Now().Add(refusedExitBound))
	defer done()
	closed, err := process.WaitClosed(bounded, helper)
	if err != nil || closed.Helper != helper {
		return nil
	}
	outcome, err := protocol.Refusal(bounded, code, closed.Output)
	if err != nil {
		return nil
	}
	return &updater.LaunchExit{Code: closed.Code, Signal: closed.Signal, Terminal: &outcome}
}

// withdraw takes the dispatch back if it certainly had no effect.
func (l *launching) withdraw(seen updater.Launch) *LaunchResult {
	code := settled.HelperNotStarted
	switch seen.Decide() {
	case updater.NeverStarted:
	case updater.RefusedBeforeMutation:
		code = settled.HelperRefused
	default:
		if seen.Status == "refused" {
			return unknownLaunch(settled.HelperRefused, seen.Reason)
		}
		return unknownLaunch(settled.HandoffUnknown, seen.Reason)
	}
	settling := l.settling
	if clock := l.service.Live.Clock; code == settled.HelperNotStarted && settling.Err() != nil {
		// Without a process ID the dispatch would hold Farol closed until the
		// Mac restarts, although it is certain that nothing ran.
		kept := context.WithoutCancel(l.active)
		late, done := clock.Effective(kept, kept, clock.Now().Add(lateWithdrawal))
		defer done()
		settling = late
	}
	result, err := l.service.withdrawOwned(settling, WithdrawRefusalCommand{UnprepareCommand: l.last(), Status: seen.Status, Reason: seen.Reason}, true)
	if err != nil {
		return unknownLaunch(delivery.StagingUnknown, seen.Reason)
	}
	return &LaunchResult{Outcome: Blocked, Code: code, Reason: seen.Reason, Record: result.Record}
}
