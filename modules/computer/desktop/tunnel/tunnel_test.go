package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
	"github.com/legrch/farol/transport/desktop"
)

// owner is a scripted tunnel owner. gate, when set, holds a start or a
// configuration until closed, and checked keeps what its check then said.
type owner struct {
	mutex   sync.Mutex
	calls   []string
	err     error
	started *client.TunnelStarted
	state   client.TunnelState
	ready   bool
	gate    chan struct{}
	entered chan struct{}
	checked error
	// confirmed is what the last wait for the final yes came to.
	confirmed error
	closing   []bool
	selected  []client.TunnelSelection
	// referenced holds the key each configuration was given.
	referenced []string
}

func (o *owner) call(name string) {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	o.calls = append(o.calls, name)
}

func (o *owner) said() []string {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	return append([]string{}, o.calls...)
}

func (o *owner) Probe(_ context.Context, selection client.TunnelSelection) (*client.TunnelProbed, error) {
	o.call("probe")
	o.selected = append(o.selected, selection)
	return &client.TunnelProbed{Executable: client.TunnelExecutable{Path: "/client", SHA256: "digest"}, Version: "1.0.0"}, o.err
}
func (o *owner) Verify(context.Context, client.TunnelExecutable) error {
	o.call("verify")
	return o.err
}
func (o *owner) Configure(ctx context.Context, configuration client.TunnelConfiguration) error {
	o.call("configure")
	o.referenced = append(o.referenced, configuration.CredentialReference)
	o.hold(ctx, configuration.Check)
	if err := o.confirm(ctx, configuration.Confirm); err != nil {
		return err
	}
	return o.err
}
func (o *owner) Doctor(context.Context, client.TunnelDoctor) error { o.call("doctor"); return o.err }
func (o *owner) Start(ctx context.Context, start client.TunnelStart) (*client.TunnelStarted, error) {
	o.call("start")
	o.hold(ctx, start.Check)
	if err := o.confirm(ctx, start.Confirm); err != nil {
		return nil, err
	}
	return o.started, o.err
}
func (o *owner) confirm(ctx context.Context, yes func(context.Context) error) error {
	err := yes(ctx)
	o.mutex.Lock()
	defer o.mutex.Unlock()
	o.confirmed = err
	return err
}
func (o *owner) hold(ctx context.Context, check func(context.Context) error) {
	if o.gate != nil {
		close(o.entered)
		<-o.gate
		o.checked = check(ctx)
	}
}
func (o *owner) Stop() error               { o.call("stop"); return o.err }
func (o *owner) Shutdown() error           { o.call("shutdown"); return o.err }
func (o *owner) State() client.TunnelState { return o.state }
func (o *owner) Ready(context.Context) bool {
	o.call("ready")
	return o.ready
}
func (o *owner) Health(context.Context) *client.TunnelHealth   { return nil }
func (o *owner) Polling(context.Context) *client.TunnelPolling { return nil }
func (o *owner) Closing(announce bool)                         { o.closing = append(o.closing, announce) }

var host = wire.ComputerTunnelHost{Root: "/root", Home: "/home", Temp: "/temp"}

const savedKey = "file:/private/control-plane-api-key"

// keys is the key's owner as a configuration asks it.
type keys struct {
	stored bool
	err    error
}

func (k keys) Reference(context.Context) (string, bool, error) {
	if !k.stored || k.err != nil {
		return "", k.stored, k.err
	}
	return savedKey, true, nil
}

type served struct {
	t       *testing.T
	adapter *Adapter
	owner   *owner
	report  func(client.TunnelReport)
	builds  int
}

func serve(t *testing.T) *served {
	t.Helper()
	s := &served{t: t, owner: &owner{}}
	s.adapter = New(func(got Host, report func(client.TunnelReport)) (client.Tunnel, error) {
		if got != (Host{Root: host.Root, Home: host.Home, Temp: host.Temp}) {
			return nil, errors.New("another host")
		}
		s.builds++
		s.report = report
		return s.owner, nil
	})
	s.adapter.Key(keys{stored: true})
	t.Cleanup(func() { _ = s.adapter.Close() })
	return s
}

func (s *served) call(method string, body any) *desktop.Outcome {
	s.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		s.t.Fatal(err)
	}
	request := desktop.Request{RequestID: "request", Body: raw}
	if wire.RequiresOperationID(method) {
		request.OperationID = "operation"
	}
	out, err := s.adapter.Methods()[method].Handle(context.Background(), request)
	if err != nil {
		s.t.Fatal(method, err)
	}
	return out
}

func (s *served) observe(body wire.ComputerTunnelObserve) wire.ComputerTunnelObservation {
	s.t.Helper()
	out := s.call("computer.tunnel.observe", body)
	var answer wire.ComputerTunnelObservation
	if out.Status != "ok" || json.Unmarshal(out.Data, &answer) != nil {
		s.t.Fatal(out)
	}
	return answer
}

// done waits for the result of the job a call answered.
func (s *served) done(out *desktop.Outcome) wire.ComputerTunnelDone {
	s.t.Helper()
	var job wire.ComputerTunnelJob
	if out.Status != "ok" || json.Unmarshal(out.Data, &job) != nil {
		s.t.Fatal(out)
	}
	next := true
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		seen := s.observe(wire.ComputerTunnelObserve{Next: &next})
		if seen.Admit != nil {
			s.call("computer.tunnel.admit", wire.ComputerTunnelJob{Job: *seen.Admit})
		}
		if got := seen.Done; got != nil {
			if got.Job != job.Job {
				s.t.Fatal("another job", got.Job, job.Job)
			}
			return *got
		}
	}
	s.t.Fatal("no result")
	return wire.ComputerTunnelDone{}
}

func starting(stops string) wire.ComputerTunnelStart {
	return wire.ComputerTunnelStart{Host: host, Executable: wire.ComputerTunnelExecutable{Path: "/client", Sha256: "digest"},
		ConnectorGeneration: "1", ComputerGeneration: "2", BuildId: "build", LaunchContractSha256: "contract", Stops: stops}
}

// The desktop names no key: the owner is given the saved one, and a
// configuration without one never reaches it.
func TestAConfigurationIsGivenTheSavedKey(t *testing.T) {
	s := serve(t)
	if got := s.done(s.call("computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: host})); got.Status != "ok" {
		t.Fatal(got)
	}
	if !slices.Equal(s.owner.referenced, []string{savedKey}) {
		t.Fatal(s.owner.referenced)
	}
	for code, held := range map[string]capability.StartKeys{
		"CONNECTOR_CREDENTIAL_REQUIRED":     keys{},
		"CONNECTOR_CREDENTIAL_STORE_FAILED": keys{err: errors.New("unreadable /private/key")},
	} {
		s := serve(t)
		s.adapter.Key(held)
		if out := s.call("computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: host}); out.Status != "refused" || out.Code != code {
			t.Fatal(code, out)
		}
		if len(s.owner.said()) != 0 {
			t.Fatal(code, s.owner.said())
		}
	}
	unkeyed := serve(t)
	unkeyed.adapter.Key(nil)
	if out := unkeyed.call("computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: host}); out.Code != "CONNECTOR_CREDENTIAL_STORE_FAILED" {
		t.Fatal(out)
	}
}

func TestLongCallsAnswerAJobAndDeliverThroughTheQueue(t *testing.T) {
	s := serve(t)
	s.owner.started = &client.TunnelStarted{Outcome: client.TunnelReady, RuntimeGeneration: "generation", HealthURL: "http://127.0.0.1:1234"}
	if got := s.done(s.call("computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: host})); got.Status != "ok" || got.Code != nil {
		t.Fatal(got)
	}
	if got := s.done(s.call("computer.tunnel.doctor", wire.ComputerTunnelDoctor{Host: host})); got.Status != "ok" {
		t.Fatal(got)
	}
	got := s.done(s.call("computer.tunnel.start", starting("0")))
	if got.Status != "ok" || *got.Outcome != "ready" || *got.HealthBaseUrl != "http://127.0.0.1:1234" || got.Code != nil {
		t.Fatal(got)
	}
	probed := s.done(s.call("computer.tunnel.probe", wire.ComputerTunnelProbe{Host: host, ExecutablePath: "/picked"}))
	if *probed.CanonicalPath != "/client" || *probed.Version != "1.0.0" || s.owner.selected[0].Expected != nil {
		t.Fatal(probed)
	}
	verify := true
	digest := "digest"
	s.done(s.call("computer.tunnel.probe", wire.ComputerTunnelProbe{Host: host, ExecutablePath: "/client", ExpectedSha256: &digest, VerifyOnly: &verify}))
	if calls := s.owner.said(); calls[len(calls)-1] != "verify" || s.builds != 1 {
		t.Fatal(calls, s.builds)
	}
}

func TestAFailureKeepsItsClass(t *testing.T) {
	for _, c := range []struct {
		err    error
		status string
		code   string
	}{
		{failure.New(failure.Refused, "CONNECTOR_ALREADY_RUNNING"), "refused", "CONNECTOR_ALREADY_RUNNING"},
		{failure.New(failure.Unknown, "CONNECTOR_CONFIGURE_OUTCOME_UNKNOWN"), "unknown", "CONNECTOR_CONFIGURE_OUTCOME_UNKNOWN"},
		{failure.New(failure.Failed, "CONNECTOR_DOCTOR_FAILED"), "failed", "CONNECTOR_DOCTOR_FAILED"},
		{errors.New("unclassified /private/text"), "unknown", ""},
	} {
		if got := ended(c.err); got.Status != c.status || value(got.Code) != c.code {
			t.Error(c.err, got)
		}
	}
}

// A Stop wins: a start the desktop asked for before it saw the Stop runs
// nothing, and one already under way is withdrawn.
func TestAStopWinsOverALaterStart(t *testing.T) {
	s := serve(t)
	s.done(s.call("computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: host}))
	if got := s.done(s.call("computer.tunnel.stop", wire.Empty{})); got.Status != "ok" {
		t.Fatal(got)
	}
	if out := s.call("computer.tunnel.start", starting("0")); out.Status != "refused" || out.Code != withdrawn {
		t.Fatal(out)
	}
	if calls := s.owner.said(); len(calls) != 2 || calls[1] != "stop" {
		t.Fatal(calls)
	}
	if got := s.observe(wire.ComputerTunnelObserve{}).State.Stops; got != "1" {
		t.Fatal(got)
	}

	s.owner.gate, s.owner.entered = make(chan struct{}), make(chan struct{})
	s.owner.started = &client.TunnelStarted{Outcome: client.TunnelUnreachable, RuntimeGeneration: "generation", Code: client.TunnelExitedEarly}
	start := s.call("computer.tunnel.start", starting("1"))
	<-s.owner.entered
	stop := s.call("computer.tunnel.stop", wire.Empty{})
	s.done(stop)
	close(s.owner.gate)
	s.done(start)
	if !errors.Is(s.owner.checked, errStopped) || !errors.Is(s.owner.checked, client.ErrStopAsked) {
		t.Fatal("a start under way was not withdrawn", s.owner.checked)
	}
}

// A withdrawn call is refused where its owner asks last, without a Stop: the
// stop count stays, nothing is ended, and only the named job is withdrawn.
func TestAWithdrawnJobIsNoLongerAdmitted(t *testing.T) {
	calls := map[string]struct {
		method string
		body   any
	}{
		"start":     {"computer.tunnel.start", starting("0")},
		"configure": {"computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: host}},
	}
	for name, c := range calls {
		for _, withdraws := range []bool{true, false} {
			s := serve(t)
			s.owner.started = &client.TunnelStarted{Outcome: client.TunnelReady, RuntimeGeneration: "generation"}
			s.owner.gate, s.owner.entered = make(chan struct{}), make(chan struct{})
			out := s.call(c.method, c.body)
			<-s.owner.entered
			var job wire.ComputerTunnelJob
			if err := json.Unmarshal(out.Data, &job); err != nil {
				t.Fatal(err)
			}
			if !withdraws {
				job.Job += "0"
			}
			if answer := s.call("computer.tunnel.withdraw", job); answer.Status != "ok" {
				t.Fatal(name, answer)
			}
			close(s.owner.gate)
			s.done(out)
			if errors.Is(s.owner.checked, errStopped) != withdraws || (s.owner.checked == nil) == withdraws {
				t.Fatal(name, withdraws, s.owner.checked)
			}
			// A late withdraw finds no job and changes nothing.
			s.call("computer.tunnel.withdraw", job)
			state := s.observe(wire.ComputerTunnelObserve{}).State
			if said := s.owner.said(); len(said) != 1 || state.Stops != "0" || len(s.adapter.running) != 0 {
				t.Fatal(name, said, state.Stops, s.adapter.running)
			}
			s.owner.gate = nil
			if got := s.done(s.call(c.method, c.body)); got.Status != "ok" {
				t.Fatal(name, "a later call is refused", got)
			}
		}
	}
}

// asked waits for the owner's question of the job a call answered.
func (s *served) asked(out *desktop.Outcome) wire.ComputerTunnelJob {
	s.t.Helper()
	var job wire.ComputerTunnelJob
	if out.Status != "ok" || json.Unmarshal(out.Data, &job) != nil {
		s.t.Fatal(out)
	}
	next := true
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		seen := s.observe(wire.ComputerTunnelObserve{Next: &next})
		if seen.Done != nil {
			s.t.Fatal("ended without asking", *seen.Done)
		}
		if seen.Admit != nil {
			if *seen.Admit != job.Job {
				s.t.Fatal("another job", *seen.Admit, job.Job)
			}
			return job
		}
	}
	s.t.Fatal("never asked")
	return job
}

// A configuration or a start waits for one yes for its job, asked through the
// queue. A Stop or a withdrawal that came first refuses it, and so does no yes
// in time: nothing is written or spawned.
func TestACallWaitsForTheFinalYes(t *testing.T) {
	for method, body := range map[string]any{
		"computer.tunnel.start":     starting("0"),
		"computer.tunnel.configure": wire.ComputerTunnelConfigure{Host: host},
	} {
		for name, c := range map[string]struct {
			before  string
			admits  string
			outcome string
		}{
			"yes":        {"", "ok", "ok"},
			"stop":       {"computer.tunnel.stop", "refused", "refused"},
			"withdrawal": {"computer.tunnel.withdraw", "refused", "refused"},
		} {
			s := serve(t)
			s.owner.started = &client.TunnelStarted{Outcome: client.TunnelReady, RuntimeGeneration: "generation"}
			out := s.call(method, body)
			job := s.asked(out)
			switch c.before {
			case "computer.tunnel.stop":
				s.call(c.before, wire.Empty{})
			case "computer.tunnel.withdraw":
				s.call(c.before, job)
			}
			if got := s.call("computer.tunnel.admit", job); got.Status != c.admits {
				t.Fatal(method, name, got)
			}
			var done wire.ComputerTunnelDone
			next := true
			for done.Job != job.Job {
				if got := s.observe(wire.ComputerTunnelObserve{Next: &next}).Done; got != nil {
					done = *got
				}
			}
			if done.Status != c.outcome || (s.owner.confirmed == nil) != (c.outcome == "ok") {
				t.Fatal(method, name, done, s.owner.confirmed)
			}
		}
		s := serve(t)
		s.adapter.yesWait = 20 * time.Millisecond
		out := s.call(method, body)
		job := s.asked(out)
		if got := s.done(out); got.Status != "refused" || value(got.Code) != withdrawn {
			t.Fatal(method, "no yes", got)
		}
		if late := s.call("computer.tunnel.admit", job); late.Status != "refused" || late.Code != withdrawn {
			t.Fatal(method, "late yes", late)
		}
	}
	s := serve(t)
	if got := s.call("computer.tunnel.admit", wire.ComputerTunnelJob{Job: "9"}); got.Status != "refused" {
		t.Fatal("a job that never asked", got)
	}
}

// Every state says which of two is later.
func TestEveryStateCarriesARisingRevision(t *testing.T) {
	s := serve(t)
	last := uint64(0)
	for range 3 {
		s.done(s.call("computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: host}))
		got, err := strconv.ParseUint(s.observe(wire.ComputerTunnelObserve{}).State.Revision, 10, 64)
		if err != nil || got <= last {
			t.Fatal(got, last, err)
		}
		last = got
	}
}

func TestAStopBeforeAnyHostHasNothingToEnd(t *testing.T) {
	s := serve(t)
	if got := s.done(s.call("computer.tunnel.stop", wire.Empty{})); got.Status != "ok" || s.builds != 0 {
		t.Fatal(got, s.builds)
	}
}

func TestOneHostForABackend(t *testing.T) {
	s := serve(t)
	s.done(s.call("computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: host}))
	other := host
	other.Root = "/other"
	if out := s.call("computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: other}); out.Status != "refused" || out.Code != unusable {
		t.Fatal(out)
	}
	for method, body := range map[string]any{"computer.tunnel.configure": struct{}{}, "computer.tunnel.observe": map[string]any{"more": 1}} {
		if out := s.call(method, body); out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Error(method, out)
		}
	}
}

// The transport rows of the desktop rule this replaced.
func TestObserveJudgesTheSupervisedRuntime(t *testing.T) {
	var table struct {
		Cases []struct {
			Name  string `json:"name"`
			Op    string `json:"op"`
			Input struct {
				Terminal *struct {
					State             string `json:"state"`
					RuntimeGeneration string `json:"runtimeGeneration"`
				} `json:"terminal"`
				RuntimeGeneration string `json:"runtimeGeneration"`
				Healthy           bool   `json:"healthy"`
			} `json:"input"`
			Answer struct {
				Verdict string `json:"verdict"`
			} `json:"answer"`
		} `json:"cases"`
	}
	raw, err := os.ReadFile("../../../../tests/fixtures/connector-verdict-cases.json")
	if err != nil || json.Unmarshal(raw, &table) != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, row := range table.Cases {
		if row.Op != "transport" {
			continue
		}
		ran++
		s := serve(t)
		s.done(s.call("computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: host}))
		s.owner.ready = row.Input.Healthy
		ready := row.Input.Healthy
		if terminal := row.Input.Terminal; terminal != nil {
			s.owner.state = client.TunnelState{Running: true, RuntimeGeneration: terminal.RuntimeGeneration}
			if terminal.State != "running" {
				s.owner.state.Exit = &client.TunnelExit{Exited: terminal.State == "exited"}
			}
			// Another generation than the one sampled is never ready.
			ready = ready && terminal.RuntimeGeneration == row.Input.RuntimeGeneration
		}
		got := s.observe(wire.ComputerTunnelObserve{Ready: &row.Input.RuntimeGeneration})
		if *got.Ready != ready || *got.Verdict != row.Answer.Verdict {
			t.Error(row.Name, *got.Ready, *got.Verdict)
		}
	}
	if ran == 0 {
		t.Fatal("no rows")
	}
}

func TestReportsAndClosingCross(t *testing.T) {
	s := serve(t)
	s.done(s.call("computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: host}))
	announce, back := true, false
	s.observe(wire.ComputerTunnelObserve{Closing: &announce})
	s.observe(wire.ComputerTunnelObserve{Closing: &back})
	if len(s.owner.closing) != 2 || !s.owner.closing[0] || s.owner.closing[1] {
		t.Fatal(s.owner.closing)
	}
	code := 7
	s.report(client.TunnelReport{Source: client.TunnelClientSource, Event: "exit", Code: "CONNECTOR_TUNNEL_EXIT", Phase: client.TunnelActive, RuntimeGeneration: "generation", ExitCode: &code})
	s.report(client.TunnelReport{Source: client.TunnelAnchorSource, Event: "cleanup-unknown", Code: "CONNECTOR_STOP_UNCONFIRMED", Unknown: true, Phase: client.TunnelClosing, RuntimeGeneration: "generation", Forced: true})
	next := true
	first := s.observe(wire.ComputerTunnelObserve{Next: &next}).Report
	second := s.observe(wire.ComputerTunnelObserve{Next: &next}).Report
	if first.State != "observed" || *first.ExitCode != 7 || first.Phase != "active" || second.State != "outcome_unknown" || !second.Forced || second.ExitCode != nil {
		t.Fatal(*first, *second)
	}
}

func TestCloseEndsTheTunnelAndTakesNoMoreWork(t *testing.T) {
	s := serve(t)
	s.done(s.call("computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: host}))
	if err := s.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if calls := s.owner.said(); calls[len(calls)-1] != "shutdown" {
		t.Fatal(calls)
	}
	if out := s.call("computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: host}); out.Status != "refused" {
		t.Fatal(out)
	}
}

func TestRunningIsTheSupervisedClientOfAJoinedOwner(t *testing.T) {
	var none *Adapter
	s := serve(t)
	if none.Running() || s.adapter.Running() {
		t.Fatal("a client without an owner")
	}
	s.done(s.call("computer.tunnel.configure", wire.ComputerTunnelConfigure{Host: host}))
	if s.adapter.Running() {
		t.Fatal("running before a start")
	}
	s.owner.state = client.TunnelState{Running: true}
	if !s.adapter.Running() {
		t.Fatal("the running client is not told")
	}
}
