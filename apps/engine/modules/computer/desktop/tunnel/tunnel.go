// Package tunnel is the desktop adapter of the connector's tunnel client: the
// computer.tunnel.* methods over its one owner, and the queue through which the
// longer calls and the lifecycle reports come back. The desktop reads the client
// and probes a file. It configures, starts and stops none: the connector's owner
// in this process does, through Client.
//
// A refused answer says that the call changed nothing. An unknown one says that
// it may have.
package tunnel

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

const (
	withdrawn = "CONNECTOR_ADMISSION_WITHDRAWN"
	unusable  = "CONNECTOR_RUNTIME_OPTIONS_INVALID"
	unjudged  = "SETTINGS_UNAVAILABLE"
)

// nextWait bounds one wait for the next item, so that the call ends by itself.
const nextWait = 2 * time.Second

// Host is where the desktop keeps the connector: its private root and what the
// client is given as HOME and TMPDIR.
type Host struct{ Root, Home, Temp string }

// Build makes the one tunnel owner of a backend.
type Build func(Host, func(client.TunnelReport)) (client.Tunnel, error)

// Judge is the connection's owner, which decides over the saved settings what the
// desktop may ask of the tunnel and what a sample says.
type Judge interface {
	Client(context.Context, connection.ClientQuery) (*connection.ClientResult, error)
	Admit(context.Context, connection.AdmitQuery) (*connection.AdmitResult, error)
	Judge(context.Context, connection.JudgeCommand) (*connection.JudgeResult, error)
}

// Adapter is the desktop side of one backend's tunnel owner.
type Adapter struct {
	build  Build
	queue  *queue
	stop   context.Context
	cancel context.CancelFunc
	jobs   sync.WaitGroup

	mutex sync.Mutex
	owner client.Tunnel
	host  Host
	judge Judge
	// stops counts the Stops received.
	stops  uint64
	number uint64
	shut   bool

	// snapshots orders the states answered: a higher revision is a later one.
	// It is taken before mutex.
	snapshots sync.Mutex
	revision  uint64
}

// New serves the owner build makes once the desktop names its host.
func New(build Build) *Adapter {
	stop, cancel := context.WithCancel(context.Background())
	return &Adapter{build: build, queue: newQueue(), stop: stop, cancel: cancel}
}

// Judged names who judges what the desktop asks. Until then, and where there is
// none, a choice of a client and a health check are refused.
func (a *Adapter) Judged(by Judge) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.judge = by
}

func (a *Adapter) judged() Judge {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	return a.judge
}

// State is the observation of the one owner, zero before one is built and where
// there is no adapter.
func (a *Adapter) State() client.TunnelState {
	if a == nil {
		return client.TunnelState{}
	}
	a.mutex.Lock()
	owner := a.owner
	a.mutex.Unlock()
	if owner == nil {
		return client.TunnelState{}
	}
	return owner.State()
}

// Methods exposes the tunnel owner and its queue.
func (a *Adapter) Methods() map[string]envelope.Method {
	return map[string]envelope.Method{
		"computer.tunnel.probe":   {Handle: a.probe},
		"computer.tunnel.observe": {Concurrent: true, Handle: a.observe},
	}
}

func refused(code string) (*envelope.Outcome, error) {
	return &envelope.Outcome{Status: "refused", Code: code}, nil
}

// use answers the owner of this host, and builds it for the first one.
func (a *Adapter) use(host Host) (client.Tunnel, string) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.shut {
		return nil, withdrawn
	}
	if a.owner == nil {
		owner, err := a.build(host, a.reported)
		if err != nil {
			return nil, unusable
		}
		a.owner, a.host = owner, host
	}
	if a.host != host {
		return nil, unusable
	}
	return a.owner, ""
}

// job runs one longer call. Its result goes through the queue under the number
// answered now.
func (a *Adapter) job(run func(context.Context) wire.ComputerTunnelDone) (*envelope.Outcome, error) {
	a.mutex.Lock()
	if a.shut {
		a.mutex.Unlock()
		return refused(withdrawn)
	}
	a.number++
	number := strconv.FormatUint(a.number, 10)
	a.jobs.Add(1)
	a.mutex.Unlock()
	go func() {
		defer a.jobs.Done()
		done := run(a.stop)
		done.Job = number
		a.queue.push(item{done: &done})
	}()
	return envelope.ShapedResult("ComputerTunnelJob", wire.ComputerTunnelJob{Job: number}, nil)
}

// probe asks a file for its version, for the choice of a new client, or only
// confirms that a saved one is still the same. A choice is judged before the file
// is run and again after it.
func (a *Adapter) probe(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.ComputerTunnelProbe
	if !envelope.DecodeRead(r, "ComputerTunnelProbe", &body) {
		return envelope.InvalidRequest()
	}
	owner, code := a.use(Host{Root: body.Host.Root, Home: body.Host.Home, Temp: body.Host.Temp})
	if code != "" {
		return refused(code)
	}
	if body.VerifyOnly != nil && *body.VerifyOnly {
		return a.job(func(ctx context.Context) wire.ComputerTunnelDone {
			return ended(owner.Verify(ctx, client.TunnelExecutable{Path: body.ExecutablePath, SHA256: value(body.ExpectedSha256)}))
		})
	}
	judge := a.judged()
	if code := chosen(ctx, judge, false); code != "" {
		return refused(code)
	}
	selection := client.TunnelSelection{Path: body.ExecutablePath}
	if body.ExpectedPath != nil || body.ExpectedSha256 != nil {
		selection.Expected = &client.TunnelExecutable{Path: value(body.ExpectedPath), SHA256: value(body.ExpectedSha256)}
	}
	return a.job(func(ctx context.Context) wire.ComputerTunnelDone {
		probed, err := owner.Probe(ctx, selection)
		if err != nil {
			return ended(err)
		}
		if code := chosen(ctx, judge, true); code != "" {
			return ended(failure.New(failure.Refused, code))
		}
		done := ended(nil)
		done.CanonicalPath, done.Sha256, done.Version = text(probed.Executable.Path), text(probed.Executable.SHA256), text(probed.Version)
		return done
	})
}

// chosen is the code that refuses the choice of a client, empty where it may be
// made. An answer that is lost refuses it.
func chosen(ctx context.Context, judge Judge, probed bool) string {
	if judge == nil {
		return unjudged
	}
	answer, err := judge.Client(ctx, connection.ClientQuery{Probed: probed})
	if err != nil {
		return unjudged
	}
	return answer.Refused
}

// ended classifies the end of a call. An unclassified failure is unknown.
func ended(err error) wire.ComputerTunnelDone {
	if err == nil {
		return wire.ComputerTunnelDone{Status: "ok"}
	}
	done := wire.ComputerTunnelDone{Status: "unknown"}
	var classified *failure.Error
	if !errors.As(err, &classified) {
		return done
	}
	done.Code = text(classified.Code())
	switch classified.Kind() {
	case failure.Refused, failure.Unavailable:
		done.Status = "refused"
	case failure.Failed:
		done.Status = "failed"
	}
	return done
}

// observe answers the state, with what the caller asked for: the next item of
// the queue, or one read of the running tunnel. Asked for the readiness and the
// poll counters together it is the owner's health check, which is judged.
func (a *Adapter) observe(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.ComputerTunnelObserve
	if !envelope.DecodeRead(r, "ComputerTunnelObserve", &body) {
		return envelope.InvalidRequest()
	}
	if body.Ready != nil && body.Polling != nil && *body.Polling {
		return a.check(ctx, *body.Ready)
	}
	a.mutex.Lock()
	owner := a.owner
	a.mutex.Unlock()
	var answer wire.ComputerTunnelObservation
	if body.Next != nil && *body.Next {
		next := a.queue.take(ctx, nextWait)
		answer.Done, answer.Report = next.done, next.report
	}
	if body.Ready != nil {
		ready := owner != nil && owner.Ready(ctx)
		answer.Ready = &ready
	}
	if owner != nil && body.Health != nil && *body.Health {
		answer.Health = health(owner.Health(ctx))
	}
	if owner != nil && body.Polling != nil && *body.Polling {
		answer.Polling = polling(owner.Polling(ctx))
	}
	answer.State = a.state(owner)
	if body.Ready != nil {
		*answer.Ready, answer.Verdict = sampled(answer.State, *body.Ready, *answer.Ready)
	}
	return envelope.ShapedResult("ComputerTunnelObservation", answer, nil)
}

func (a *Adapter) state(owner client.Tunnel) wire.ComputerTunnelState {
	a.snapshots.Lock()
	defer a.snapshots.Unlock()
	a.revision++
	// The count first: a state read after a Stop must not carry an older one.
	a.mutex.Lock()
	state := wire.ComputerTunnelState{Stops: strconv.FormatUint(a.stops, 10), Revision: strconv.FormatUint(a.revision, 10)}
	a.mutex.Unlock()
	if owner == nil {
		return state
	}
	observed := owner.State()
	state.Running, state.Unresolved = observed.Running, observed.Unresolved
	state.RuntimeGeneration = text(observed.RuntimeGeneration)
	if exit := observed.Exit; exit != nil {
		state.Exit = &wire.ComputerTunnelExit{Exited: exit.Exited, Code: status(exit.Code), Signal: text(exit.Signal)}
	}
	return state
}

// sampled reads one probe of the runtime the caller supervises. The probe asked
// whatever runs now: another generation than the one sampled is never ready for
// it.
func sampled(state wire.ComputerTunnelState, runtime string, ready bool) (bool, *string) {
	if running := value(state.RuntimeGeneration); running != "" && running != runtime {
		ready = false
	}
	return ready, text(string(connector.TransportVerdict(seen(state), runtime, ready)))
}

func seen(state wire.ComputerTunnelState) *connector.TunnelObservation {
	return connector.ObserveTunnel(value(state.RuntimeGeneration), state.Exit != nil, state.Exit != nil && state.Exit.Exited)
}

func (a *Adapter) reported(report client.TunnelReport) {
	state := "observed"
	if report.Unknown {
		state = "outcome_unknown"
	}
	a.queue.push(item{report: &wire.ComputerTunnelReport{
		Source: report.Source, Event: report.Event, Code: report.Code, State: state, Phase: report.Phase,
		RuntimeGeneration: report.RuntimeGeneration, ExitCode: status(report.ExitCode), Signal: text(report.Signal), Forced: report.Forced,
	}})
}

// Close ends the tunnel and joins the jobs.
func (a *Adapter) Close() error {
	a.mutex.Lock()
	a.shut = true
	a.stops++
	owner := a.owner
	a.mutex.Unlock()
	a.cancel()
	var err error
	if owner != nil {
		err = owner.Shutdown()
	}
	a.jobs.Wait()
	return err
}

// Running reports a tunnel client under way, as the folder commands ask before
// they withdraw or verify a folder. Without an owner there is none, as where no
// tunnel was joined at all.
func (a *Adapter) Running() bool {
	if a == nil {
		return false
	}
	a.mutex.Lock()
	owner := a.owner
	a.mutex.Unlock()
	return owner != nil && owner.State().Running
}

// text is an optional field: empty is left out.
func text(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func value(optional *string) string {
	if optional == nil {
		return ""
	}
	return *optional
}

// status is an exit code, left out when there is none or it cannot be one.
func status(code *int) *int32 {
	if code == nil || int(int32(*code)) != *code {
		return nil
	}
	result := int32(*code)
	return &result
}
