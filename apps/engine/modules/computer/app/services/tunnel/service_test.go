package tunnel

import (
	"context"
	"errors"
	"sync"
	"testing"

	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/pkg/clock"
)

// owner is a scripted tunnel owner.
type owner struct {
	mutex    sync.Mutex
	calls    []string
	err      error
	state    tunnel.State
	ready    bool
	polled   *tunnel.Polling
	health   *tunnel.Health
	closing  []bool
	selected []tunnel.Selection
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

func (o *owner) Probe(_ context.Context, selection tunnel.Selection) (*tunnel.Probed, error) {
	o.call("probe")
	o.selected = append(o.selected, selection)
	return &tunnel.Probed{
		Executable: tunnel.Executable{
			Path:   "/client",
			SHA256: "digest",
		},
		Version: "1.0.0",
	}, o.err
}

func (o *owner) Verify(context.Context, tunnel.Executable) error {
	o.call("verify")
	return o.err
}

func (o *owner) Configure(context.Context, clientport.TunnelConfiguration) error {
	o.call("configure")
	return o.err
}

func (o *owner) Doctor(context.Context, clientport.TunnelDoctor) error {
	o.call("doctor")
	return o.err
}

func (o *owner) Start(context.Context, clientport.TunnelStart) (*clientport.TunnelStarted, error) {
	o.call("start")
	return nil, o.err
}

func (o *owner) Stop() error { o.call("stop"); return o.err }

func (o *owner) Left(context.Context) error { o.call("left"); return o.err }

func (o *owner) Shutdown() error { o.call("shutdown"); return o.err }

func (o *owner) State() tunnel.State { return o.state }

func (o *owner) Ready(context.Context) bool {
	o.call("ready")
	return o.ready
}

func (o *owner) Health(context.Context) *tunnel.Health {
	o.call("health")
	return o.health
}

func (o *owner) Polling(context.Context) *tunnel.Polling {
	o.call("polling")
	return o.polled
}

func (o *owner) Closing(announce bool) { o.closing = append(o.closing, announce) }

// judge is a scripted owner of the connection. It admits what no code refuses.
type judge struct {
	before string
	after  string
	admit  string
	judged capabilityport.TunnelJudgement
	// fails is what a choice and an admission fail with, lost what a judgement does.
	fails   error
	lost    error
	asked   []string
	samples []connector.HealthSample
}

func (j *judge) Client(_ context.Context, probed bool) (*capabilityport.TunnelAdmission, error) {
	if probed {
		return &capabilityport.TunnelAdmission{Refused: j.after}, j.fails
	}
	return &capabilityport.TunnelAdmission{Refused: j.before}, j.fails
}

func (j *judge) Admit(_ context.Context, runtime string) (*capabilityport.TunnelAdmission, error) {
	j.asked = append(j.asked, runtime)
	return &capabilityport.TunnelAdmission{Refused: j.admit}, j.fails
}

func (j *judge) Judge(_ context.Context, sample connector.HealthSample) (*capabilityport.TunnelJudgement, error) {
	j.samples = append(j.samples, sample)
	return &j.judged, j.lost
}

var host = tunnel.Host{
	Root: "/root",
	Home: "/home",
	Temp: "/temp",
}

type served struct {
	*Service
	t      *testing.T
	client *tunnelcap.Capability
	owner  *owner
	judge  *judge
	report func(tunnel.Report)
	builds int
}

func serve(t *testing.T) *served {
	t.Helper()
	s := &served{
		t:     t,
		owner: &owner{},
		judge: &judge{},
	}
	s.client = tunnelcap.New(tunnelcap.Deps{Factory: tunnelBuild(func(got tunnel.Host, report func(tunnel.Report)) (clientport.Tunnel, error) {
		if got != host {
			return nil, errors.New("another host")
		}
		s.builds++
		s.report = report
		return s.owner, nil
	})})
	s.Service = New(Deps{
		Tunnel: s.client,
		Timers: clock.System{},
	})
	s.judgedBy(s.judge)
	t.Cleanup(func() { _ = s.close() })
	return s
}

func (s *served) judgedBy(by capabilityport.TunnelJudge) {
	s.client.Judge(by)
}

func (s *served) close() error {
	err := s.CloseTunnel(context.Background())
	return err
}

// owned builds the owner of the host, as the first start does.
func (s *served) owned() {
	s.t.Helper()
	if code := s.client.Use(host).Code; code != "" {
		s.t.Fatal(code)
	}
}

func (s *served) probe(command ProbeTunnelCommand) *ProbeTunnelResult {
	s.t.Helper()
	got, err := s.ProbeTunnel(context.Background(), command)
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

func (s *served) observe(cmd ObserveTunnelCommand) *ObserveTunnelResult {
	s.t.Helper()
	got, err := s.ObserveTunnel(context.Background(), cmd)
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

func (s *served) check(runtime string) *tunnel.Check {
	s.t.Helper()
	got, err := s.client.Check(context.Background(), runtime)
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

// Every state says which of two is later.
func TestEveryStateCarriesARisingRevision(t *testing.T) {
	s := serve(t)
	last := uint64(0)
	for range 3 {
		s.owned()
		got := s.observe(ObserveTunnelCommand{}).State.Revision
		if got <= last {
			t.Fatal(got, last)
		}
		last = got
	}
}

type tunnelBuild func(tunnel.Host, func(tunnel.Report)) (clientport.Tunnel, error)

func (f tunnelBuild) Build(p clientport.BuildParams) (clientport.Tunnel, error) {
	return f(p.Host, p.Observer.Report)
}
func (tunnelBuild) Held(string) bool     { return false }
func (tunnelBuild) Unowned(string) error { return nil }
