package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// owner is a scripted tunnel owner.
type owner struct {
	mutex    sync.Mutex
	calls    []string
	err      error
	state    client.TunnelState
	ready    bool
	polled   *client.TunnelPolling
	closing  []bool
	selected []client.TunnelSelection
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
func (o *owner) Configure(context.Context, client.TunnelConfiguration) error {
	o.call("configure")
	return o.err
}
func (o *owner) Doctor(context.Context, client.TunnelDoctor) error { o.call("doctor"); return o.err }
func (o *owner) Start(context.Context, client.TunnelStart) (*client.TunnelStarted, error) {
	o.call("start")
	return nil, o.err
}
func (o *owner) Stop() error                { o.call("stop"); return o.err }
func (o *owner) Left(context.Context) error { o.call("left"); return o.err }
func (o *owner) Shutdown() error            { o.call("shutdown"); return o.err }
func (o *owner) State() client.TunnelState  { return o.state }
func (o *owner) Ready(context.Context) bool {
	o.call("ready")
	return o.ready
}
func (o *owner) Health(context.Context) *client.TunnelHealth { return nil }
func (o *owner) Polling(context.Context) *client.TunnelPolling {
	o.call("polling")
	return o.polled
}
func (o *owner) Closing(announce bool) { o.closing = append(o.closing, announce) }

// judge is a scripted owner of the connection. It admits what no code refuses.
type judge struct {
	before, after, admit string
	judged               connection.JudgeResult
	fails                error
	asked                []string
	samples              []connector.HealthSample
}

func (j *judge) Client(_ context.Context, query connection.ClientQuery) (*connection.ClientResult, error) {
	if query.Probed {
		return &connection.ClientResult{Refused: j.after}, j.fails
	}
	return &connection.ClientResult{Refused: j.before}, j.fails
}

func (j *judge) Admit(_ context.Context, query connection.AdmitQuery) (*connection.AdmitResult, error) {
	j.asked = append(j.asked, query.Runtime)
	return &connection.AdmitResult{Refused: j.admit}, j.fails
}

func (j *judge) Judge(_ context.Context, command connection.JudgeCommand) (*connection.JudgeResult, error) {
	j.samples = append(j.samples, command.Sample)
	return &j.judged, nil
}

var host = wire.ComputerTunnelHost{Root: "/root", Home: "/home", Temp: "/temp"}

type served struct {
	t       *testing.T
	adapter *Adapter
	owner   *owner
	judge   *judge
	report  func(client.TunnelReport)
	builds  int
}

func serve(t *testing.T) *served {
	t.Helper()
	s := &served{t: t, owner: &owner{}, judge: &judge{}}
	s.adapter = New(func(got Host, report func(client.TunnelReport)) (client.Tunnel, error) {
		if got != (Host{Root: host.Root, Home: host.Home, Temp: host.Temp}) {
			return nil, errors.New("another host")
		}
		s.builds++
		s.report = report
		return s.owner, nil
	})
	s.adapter.Judged(s.judge)
	t.Cleanup(func() { _ = s.adapter.Close() })
	return s
}

func (s *served) call(method string, body any) *envelope.Outcome {
	s.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		s.t.Fatal(err)
	}
	request := envelope.Request{RequestID: "request", Body: raw}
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

// owned builds the owner of the host, as the first start does.
func (s *served) owned() {
	s.t.Helper()
	if _, err := s.adapter.Owner(Host{Root: host.Root, Home: host.Home, Temp: host.Temp}); err != nil {
		s.t.Fatal(err)
	}
}

// done waits for the result of the job a call answered.
func (s *served) done(out *envelope.Outcome) wire.ComputerTunnelDone {
	s.t.Helper()
	var job wire.ComputerTunnelJob
	if out.Status != "ok" || json.Unmarshal(out.Data, &job) != nil {
		s.t.Fatal(out)
	}
	next := true
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		seen := s.observe(wire.ComputerTunnelObserve{Next: &next})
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

func TestLongCallsAnswerAJobAndDeliverThroughTheQueue(t *testing.T) {
	s := serve(t)
	probed := s.done(s.call("computer.tunnel.probe", wire.ComputerTunnelProbe{Host: host, ExecutablePath: "/picked"}))
	if *probed.CanonicalPath != "/client" || *probed.Version != "1.0.0" || s.owner.selected[0].Expected != nil {
		t.Fatal(probed)
	}
	path, digest := "/client", "digest"
	s.done(s.call("computer.tunnel.probe", wire.ComputerTunnelProbe{Host: host, ExecutablePath: path, ExpectedPath: &path, ExpectedSha256: &digest}))
	if expected := s.owner.selected[1].Expected; expected == nil || *expected != (client.TunnelExecutable{Path: path, SHA256: digest}) {
		t.Fatal(expected)
	}
	if calls := s.owner.said(); !slices.Equal(calls, []string{"probe", "probe"}) || s.builds != 1 {
		t.Fatal(calls, s.builds)
	}
}

// A client is chosen only where the connection's owner admits it: before its file
// is run and once more after it. A lost answer and no owner admit nothing.
func TestAChoiceOfAClientIsJudgedAroundItsProbe(t *testing.T) {
	picked := wire.ComputerTunnelProbe{Host: host, ExecutablePath: "/picked"}
	for name, row := range map[string]struct {
		judge judge
		code  string
	}{
		"an unknown outcome": {judge{before: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"}, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"},
		"a lost answer":      {judge{fails: errors.New("lost")}, "SETTINGS_UNAVAILABLE"},
	} {
		s := serve(t)
		*s.judge = row.judge
		if out := s.call("computer.tunnel.probe", picked); out.Status != "refused" || out.Code != row.code || len(s.owner.said()) != 0 {
			t.Errorf("%s: %+v after %v", name, out, s.owner.said())
		}
	}
	s := serve(t)
	s.judge.after = "CONNECTOR_STOP_REQUIRED"
	if done := s.done(s.call("computer.tunnel.probe", picked)); done.Status != "refused" || value(done.Code) != "CONNECTOR_STOP_REQUIRED" || done.Version != nil {
		t.Fatalf("%+v", done)
	}
	s.adapter.Judged(nil)
	if out := s.call("computer.tunnel.probe", picked); out.Status != "refused" || out.Code != "SETTINGS_UNAVAILABLE" {
		t.Fatal(out)
	}
}

// The desktop can read the client and probe a file. Nothing it sends configures,
// starts or stops one.
func TestTheDesktopStartsAndStopsNoClient(t *testing.T) {
	methods := serve(t).adapter.Methods()
	names := slices.Sorted(maps.Keys(methods))
	if !slices.Equal(names, []string{"computer.tunnel.observe", "computer.tunnel.probe"}) {
		t.Fatal(names)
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

// Every state says which of two is later.
func TestEveryStateCarriesARisingRevision(t *testing.T) {
	s := serve(t)
	last := uint64(0)
	for range 3 {
		s.owned()
		got, err := strconv.ParseUint(s.observe(wire.ComputerTunnelObserve{}).State.Revision, 10, 64)
		if err != nil || got <= last {
			t.Fatal(got, last, err)
		}
		last = got
	}
}

func TestOneHostForABackend(t *testing.T) {
	s := serve(t)
	s.owned()
	other := host
	other.Root = "/other"
	if out := s.call("computer.tunnel.probe", wire.ComputerTunnelProbe{Host: other}); out.Status != "refused" || out.Code != unusable {
		t.Fatal(out)
	}
	for method, body := range map[string]any{"computer.tunnel.probe": struct{}{}, "computer.tunnel.observe": map[string]any{"more": 1}} {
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
	raw, err := os.ReadFile("../../../../../../tests/fixtures/connector-verdict-cases.json")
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
		s.owned()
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
		// The readiness is never told without the connection's owner.
		if !slices.Equal(s.judge.asked, []string{row.Input.RuntimeGeneration}) || len(s.judge.samples) != 1 {
			t.Error(row.Name, s.judge.asked, s.judge.samples)
		}
	}
	if ran == 0 {
		t.Fatal("no rows")
	}
}

func TestReportsCross(t *testing.T) {
	s := serve(t)
	s.owned()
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
	s.owned()
	if err := s.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if calls := s.owner.said(); calls[len(calls)-1] != "shutdown" {
		t.Fatal(calls)
	}
	if out := s.call("computer.tunnel.probe", wire.ComputerTunnelProbe{Host: host}); out.Status != "refused" {
		t.Fatal(out)
	}
}

// The runtime closes the tunnel before it releases the store, and the backend
// closes it again for a composition that failed: the second Close asks the owner
// again and answers what the owner says.
func TestASecondCloseAsksTheOwnerAgain(t *testing.T) {
	for _, outcome := range []error{nil, errors.New("unconfirmed")} {
		s := serve(t)
		s.owned()
		s.owner.err = outcome
		for range 2 {
			if err := s.adapter.Close(); !errors.Is(err, outcome) {
				t.Fatal(err)
			}
		}
		if calls := s.owner.said(); len(calls) < 2 || calls[len(calls)-2] != "shutdown" || calls[len(calls)-1] != "shutdown" {
			t.Fatal(calls)
		}
	}
}

func TestRunningIsTheSupervisedClientOfAJoinedOwner(t *testing.T) {
	var none *Adapter
	s := serve(t)
	if none.Running() || s.adapter.Running() {
		t.Fatal("a client without an owner")
	}
	s.owned()
	if s.adapter.Running() {
		t.Fatal("running before a start")
	}
	s.owner.state = client.TunnelState{Running: true}
	if !s.adapter.Running() {
		t.Fatal("the running client is not told")
	}
}
