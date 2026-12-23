// Package tunnel is the desktop adapter of the connector's tunnel client: the
// computer.tunnel.* methods over its one owner, and the queue through which the
// longer calls and the lifecycle reports come back.
//
// A refused answer says that the call changed nothing. An unknown one says that
// it may have: the owner then refuses to configure, start or stop again. A Stop
// wins over every start the desktop asked for before it saw that stop.
//
// A configuration or a start writes or spawns only after the desktop's yes for
// its job. The owner asks through the queue once everything is prepared, and the
// desktop answers with admit at that moment. It may instead withdraw the job,
// which stops nothing that runs.
package tunnel

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
	"github.com/legrch/farol/transport/desktop"
)

const (
	withdrawn = "CONNECTOR_ADMISSION_WITHDRAWN"
	unusable  = "CONNECTOR_RUNTIME_OPTIONS_INVALID"
	keyAbsent = "CONNECTOR_CREDENTIAL_REQUIRED"
	keyFailed = "CONNECTOR_CREDENTIAL_STORE_FAILED"
)

var errStopped = failure.New(failure.Refused, withdrawn)

// nextWait bounds one wait for the next item, so that the call ends by itself.
const nextWait = 2 * time.Second

// yesWait bounds one wait for the desktop's final yes.
const yesWait = 10 * time.Second

// Host is where the desktop keeps the connector: its private root and what the
// client is given as HOME and TMPDIR.
type Host struct{ Root, Home, Temp string }

// Build makes the one tunnel owner of a backend.
type Build func(Host, func(client.TunnelReport)) (client.Tunnel, error)

// Adapter is the desktop side of one backend's tunnel owner.
type Adapter struct {
	build Build
	// keys names the saved key to a configuration; see Key.
	keys   capability.StartKeys
	queue  *queue
	stop   context.Context
	cancel context.CancelFunc
	jobs   sync.WaitGroup

	mutex sync.Mutex
	owner client.Tunnel
	host  Host
	// stops counts the Stops received. A start names the count the desktop knew.
	stops  uint64
	number uint64
	shut   bool
	// running holds the jobs under way.
	running map[string]*admission
	yesWait time.Duration

	// snapshots orders the states answered: a higher revision is a later one.
	// It is taken before mutex.
	snapshots sync.Mutex
	revision  uint64
}

// admission is where one job under way stands with the desktop.
type admission struct {
	// asked is true while the owner waits for the yes, said once it came.
	asked, said, withdrawn bool
	// over is closed once nothing is left to wait for.
	over chan struct{}
}

// end closes over; the adapter's mutex is held.
func (a *admission) end() {
	select {
	case <-a.over:
	default:
		close(a.over)
	}
}

// New serves the owner build makes once the desktop names its host.
func New(build Build) *Adapter {
	stop, cancel := context.WithCancel(context.Background())
	return &Adapter{build: build, queue: newQueue(), stop: stop, cancel: cancel,
		running: map[string]*admission{}, yesWait: yesWait}
}

// Key gives the adapter the owner of the saved key, before the methods are
// served. Without one a configuration is refused.
func (a *Adapter) Key(keys capability.StartKeys) { a.keys = keys }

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
func (a *Adapter) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.tunnel.configure": effect("ComputerTunnelConfigure", a.configure),
		"computer.tunnel.start":     effect("ComputerTunnelStart", a.start),
		"computer.tunnel.stop":      effect("Empty", a.end),
		"computer.tunnel.doctor":    read("ComputerTunnelDoctor", a.doctor),
		"computer.tunnel.probe":     read("ComputerTunnelProbe", a.probe),
		"computer.tunnel.admit":     effect("ComputerTunnelJob", a.admit),
		"computer.tunnel.withdraw":  effect("ComputerTunnelJob", a.withdraw),
		"computer.tunnel.observe":   {Concurrent: true, Handle: a.observe},
	}
}

func effect[T any](shape string, handle func(T) (*desktop.Outcome, error)) desktop.Method {
	return desktop.Method{Handle: func(_ context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body T
		if r.OperationID == "" || desktop.DecodeBody(r, shape, &body) != nil {
			return desktop.InvalidRequest()
		}
		return handle(body)
	}}
}

func read[T any](shape string, handle func(T) (*desktop.Outcome, error)) desktop.Method {
	return desktop.Method{Handle: func(_ context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body T
		if !desktop.DecodeRead(r, shape, &body) {
			return desktop.InvalidRequest()
		}
		return handle(body)
	}}
}

func refused(code string) (*desktop.Outcome, error) {
	return &desktop.Outcome{Status: "refused", Code: code}, nil
}

// use answers the owner of this host, and builds it for the first one.
func (a *Adapter) use(wanted wire.ComputerTunnelHost) (client.Tunnel, uint64, string) {
	host := Host{Root: wanted.Root, Home: wanted.Home, Temp: wanted.Temp}
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.shut {
		return nil, 0, withdrawn
	}
	if a.owner == nil {
		owner, err := a.build(host, a.reported)
		if err != nil {
			return nil, 0, unusable
		}
		a.owner, a.host = owner, host
	}
	if a.host != host {
		return nil, 0, unusable
	}
	return a.owner, a.stops, ""
}

// job runs one longer call. Its result goes through the queue under the number
// answered now.
func (a *Adapter) job(run func(ctx context.Context, number string) wire.ComputerTunnelDone) (*desktop.Outcome, error) {
	a.mutex.Lock()
	if a.shut {
		a.mutex.Unlock()
		return refused(withdrawn)
	}
	a.number++
	number := strconv.FormatUint(a.number, 10)
	a.running[number] = &admission{over: make(chan struct{})}
	a.jobs.Add(1)
	a.mutex.Unlock()
	go func() {
		defer a.jobs.Done()
		done := run(a.stop, number)
		a.mutex.Lock()
		delete(a.running, number)
		a.mutex.Unlock()
		done.Job = number
		a.queue.push(item{done: &done})
	}()
	return desktop.ShapedResult("ComputerTunnelJob", wire.ComputerTunnelJob{Job: number}, nil)
}

// admitted is the check of one job. It refuses once a Stop arrived after the
// call, or the desktop withdrew the job.
func (a *Adapter) admitted(seen uint64, number string) func(context.Context) error {
	return func(context.Context) error {
		a.mutex.Lock()
		defer a.mutex.Unlock()
		if a.stops != seen {
			return errors.Join(errStopped, client.ErrStopAsked)
		}
		if a.running[number].withdrawn {
			return errStopped
		}
		return nil
	}
}

// confirm asks the desktop for the yes of one job and waits for it, at most
// yesWait. A Stop or a withdrawal that came first, or before the answer is
// used, refuses it.
func (a *Adapter) confirm(seen uint64, number string) func(context.Context) error {
	check := a.admitted(seen, number)
	return func(ctx context.Context) error {
		if err := check(ctx); err != nil {
			return err
		}
		a.mutex.Lock()
		job := a.running[number]
		job.asked = true
		a.mutex.Unlock()
		a.queue.push(item{admit: &number})
		limit := time.NewTimer(a.yesWait)
		defer limit.Stop()
		select {
		case <-job.over:
		case <-ctx.Done():
		case <-limit.C:
		}
		a.mutex.Lock()
		job.asked = false
		said := job.said
		a.mutex.Unlock()
		if !said || ctx.Err() != nil {
			return errStopped
		}
		return check(ctx)
	}
}

// admit is the desktop's yes. A job that does not wait for it, or that a Stop or
// a withdrawal reached first, is refused.
func (a *Adapter) admit(body wire.ComputerTunnelJob) (*desktop.Outcome, error) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	job := a.running[body.Job]
	if job == nil || !job.asked || job.withdrawn {
		return refused(withdrawn)
	}
	job.said = true
	job.end()
	return desktop.ShapedResult("ComputerTunnelJob", body, nil)
}

// withdraw marks one job under way as no longer admitted. It stops nothing that
// runs and moves no stop count. A job that ended, or was never made, is left
// alone.
func (a *Adapter) withdraw(body wire.ComputerTunnelJob) (*desktop.Outcome, error) {
	a.mutex.Lock()
	if job := a.running[body.Job]; job != nil {
		job.withdrawn = true
		job.end()
	}
	a.mutex.Unlock()
	return desktop.ShapedResult("ComputerTunnelJob", body, nil)
}

// stopped counts a Stop and ends every wait for a yes: a call asked before it
// is over. The mutex is held.
func (a *Adapter) stopped() {
	a.stops++
	for _, job := range a.running {
		job.asked = false
		job.end()
	}
}

func executable(selected wire.ComputerTunnelExecutable) client.TunnelExecutable {
	return client.TunnelExecutable{Path: selected.Path, SHA256: selected.Sha256}
}

// reference names the saved key; the key file is named here and never to the
// desktop.
func (a *Adapter) reference() (string, string) {
	if a.keys == nil {
		return "", keyFailed
	}
	reference, stored, err := a.keys.Reference(a.stop)
	switch {
	case err != nil:
		return "", keyFailed
	case !stored:
		return "", keyAbsent
	}
	return reference, ""
}

func (a *Adapter) configure(body wire.ComputerTunnelConfigure) (*desktop.Outcome, error) {
	owner, stops, code := a.use(body.Host)
	if code != "" {
		return refused(code)
	}
	reference, code := a.reference()
	if code != "" {
		return refused(code)
	}
	return a.job(func(ctx context.Context, number string) wire.ComputerTunnelDone {
		return ended(owner.Configure(ctx, client.TunnelConfiguration{
			Executable: executable(body.Executable), TunnelID: body.TunnelId, CredentialReference: reference,
			MCP:   client.TunnelMCP{Electron: body.Electron, Entry: body.Entry, LaunchContract: body.LaunchContract},
			Check: a.admitted(stops, number), Confirm: a.confirm(stops, number),
		}))
	})
}

func (a *Adapter) doctor(body wire.ComputerTunnelDoctor) (*desktop.Outcome, error) {
	owner, stops, code := a.use(body.Host)
	if code != "" {
		return refused(code)
	}
	return a.job(func(ctx context.Context, number string) wire.ComputerTunnelDone {
		return ended(owner.Doctor(ctx, client.TunnelDoctor{Executable: executable(body.Executable), Check: a.admitted(stops, number)}))
	})
}

func (a *Adapter) start(body wire.ComputerTunnelStart) (*desktop.Outcome, error) {
	connectorGeneration, first := strconv.ParseUint(body.ConnectorGeneration, 10, 64)
	computerGeneration, second := strconv.ParseUint(body.ComputerGeneration, 10, 64)
	known, third := strconv.ParseUint(body.Stops, 10, 64)
	if errors.Join(first, second, third) != nil {
		return desktop.InvalidRequest()
	}
	owner, stops, code := a.use(body.Host)
	if code != "" {
		return refused(code)
	}
	// A Stop the desktop had not seen when it asked is the newer decision.
	if known != stops {
		return refused(withdrawn)
	}
	return a.job(func(ctx context.Context, number string) wire.ComputerTunnelDone {
		started, err := owner.Start(ctx, client.TunnelStart{
			Executable: executable(body.Executable), ConnectorGeneration: connectorGeneration, ComputerGeneration: computerGeneration,
			BuildID: body.BuildId, LaunchContractSHA256: body.LaunchContractSha256,
			Check: a.admitted(stops, number), Confirm: a.confirm(stops, number),
		})
		if err != nil {
			return ended(err)
		}
		done := ended(nil)
		done.Outcome, done.RuntimeGeneration = text(string(started.Outcome)), text(started.RuntimeGeneration)
		done.HealthBaseUrl, done.Code = text(started.HealthURL), text(started.Code)
		return done
	})
}

// end is Stop. The count moves here, in the order of the pipe, so a start asked
// before it is withdrawn however the two calls run.
func (a *Adapter) end(wire.Empty) (*desktop.Outcome, error) {
	a.mutex.Lock()
	a.stopped()
	owner := a.owner
	a.mutex.Unlock()
	return a.job(func(context.Context, string) wire.ComputerTunnelDone {
		if owner == nil {
			return ended(nil)
		}
		return ended(owner.Stop())
	})
}

func (a *Adapter) probe(body wire.ComputerTunnelProbe) (*desktop.Outcome, error) {
	owner, _, code := a.use(body.Host)
	if code != "" {
		return refused(code)
	}
	selection := client.TunnelSelection{Path: body.ExecutablePath}
	if body.ExpectedPath != nil || body.ExpectedSha256 != nil {
		selection.Expected = &client.TunnelExecutable{Path: value(body.ExpectedPath), SHA256: value(body.ExpectedSha256)}
	}
	return a.job(func(ctx context.Context, _ string) wire.ComputerTunnelDone {
		if body.VerifyOnly != nil && *body.VerifyOnly {
			return ended(owner.Verify(ctx, client.TunnelExecutable{Path: body.ExecutablePath, SHA256: value(body.ExpectedSha256)}))
		}
		probed, err := owner.Probe(ctx, selection)
		if err != nil {
			return ended(err)
		}
		done := ended(nil)
		done.CanonicalPath, done.Sha256, done.Version = text(probed.Executable.Path), text(probed.Executable.SHA256), text(probed.Version)
		return done
	})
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
// the queue, or one read of the running tunnel.
func (a *Adapter) observe(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var body wire.ComputerTunnelObserve
	if !desktop.DecodeRead(r, "ComputerTunnelObserve", &body) {
		return desktop.InvalidRequest()
	}
	a.mutex.Lock()
	owner := a.owner
	a.mutex.Unlock()
	var answer wire.ComputerTunnelObservation
	if body.Next != nil && *body.Next {
		next := a.queue.take(ctx, nextWait)
		answer.Done, answer.Report, answer.Admit = next.done, next.report, next.admit
	}
	if owner != nil && body.Closing != nil {
		owner.Closing(*body.Closing)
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
		*answer.Ready, answer.Verdict = judge(answer.State, *body.Ready, *answer.Ready)
	}
	return desktop.ShapedResult("ComputerTunnelObservation", answer, nil)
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

// judge reads one probe of the runtime the caller supervises. The probe asked
// whatever runs now: another generation than the one sampled is never ready for
// it.
func judge(state wire.ComputerTunnelState, runtime string, ready bool) (bool, *string) {
	if running := value(state.RuntimeGeneration); running != "" && running != runtime {
		ready = false
	}
	return ready, verdict(state, runtime, ready)
}

// verdict judges one sample of the runtime the caller supervises.
func verdict(state wire.ComputerTunnelState, runtime string, healthy bool) *string {
	var seen *connector.TunnelObservation
	if generation := value(state.RuntimeGeneration); generation != "" {
		seen = &connector.TunnelObservation{State: "running", RuntimeGeneration: generation}
		if exit := state.Exit; exit != nil && exit.Exited {
			seen.State = "exited"
		} else if exit != nil {
			seen.State = "outcome_unknown"
		}
	}
	return text(string(connector.TransportVerdict(seen, runtime, healthy)))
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

// Close withdraws what is under way, ends the tunnel and joins the jobs.
func (a *Adapter) Close() error {
	a.mutex.Lock()
	a.shut = true
	a.stopped()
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
