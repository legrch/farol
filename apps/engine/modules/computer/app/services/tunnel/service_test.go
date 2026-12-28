package tunnel

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/clock"
)

// owner is a scripted tunnel owner.
type owner struct {
	mutex    sync.Mutex
	calls    []string
	err      error
	state    client.TunnelState
	ready    bool
	polled   *client.TunnelPolling
	health   *client.TunnelHealth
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
func (o *owner) Health(context.Context) *client.TunnelHealth {
	o.call("health")
	return o.health
}
func (o *owner) Polling(context.Context) *client.TunnelPolling {
	o.call("polling")
	return o.polled
}
func (o *owner) Closing(announce bool) { o.closing = append(o.closing, announce) }

// judge is a scripted owner of the connection. It admits what no code refuses.
type judge struct {
	before, after, admit string
	judged               capability.TunnelJudgement
	// fails is what a choice and an admission fail with, lost what a judgement does.
	fails, lost error
	asked       []string
	samples     []connector.HealthSample
}

func (j *judge) Client(_ context.Context, probed bool) (*capability.TunnelAdmission, error) {
	if probed {
		return &capability.TunnelAdmission{Refused: j.after}, j.fails
	}
	return &capability.TunnelAdmission{Refused: j.before}, j.fails
}

func (j *judge) Admit(_ context.Context, runtime string) (*capability.TunnelAdmission, error) {
	j.asked = append(j.asked, runtime)
	return &capability.TunnelAdmission{Refused: j.admit}, j.fails
}

func (j *judge) Judge(_ context.Context, sample connector.HealthSample) (*capability.TunnelJudgement, error) {
	j.samples = append(j.samples, sample)
	return &j.judged, j.lost
}

var host = Host{Root: "/root", Home: "/home", Temp: "/temp"}

type served struct {
	*Service
	t      *testing.T
	owner  *owner
	judge  *judge
	report func(client.TunnelReport)
	builds int
}

func serve(t *testing.T) *served {
	t.Helper()
	s := &served{t: t, owner: &owner{}, judge: &judge{}}
	s.Service = New(func(got Host, report func(client.TunnelReport)) (client.Tunnel, error) {
		if got != host {
			return nil, errors.New("another host")
		}
		s.builds++
		s.report = report
		return s.owner, nil
	}, clock.System{})
	s.judgedBy(s.judge)
	t.Cleanup(func() { _ = s.close() })
	return s
}

func (s *served) judgedBy(by capability.TunnelJudge) {
	s.t.Helper()
	if _, err := s.Judged(context.Background(), JudgedCommand{By: by}); err != nil {
		s.t.Fatal(err)
	}
}

func (s *served) close() error {
	_, err := s.Close(context.Background(), CloseCommand{})
	return err
}

// owned builds the owner of the host, as the first start does.
func (s *served) owned() {
	s.t.Helper()
	if _, err := s.Owner(context.Background(), OwnerCommand{Host: host}); err != nil {
		s.t.Fatal(err)
	}
}

func (s *served) probe(command ProbeCommand) *ProbeResult {
	s.t.Helper()
	got, err := s.Probe(context.Background(), command)
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

func (s *served) observe(query ObserveQuery) *ObserveResult {
	s.t.Helper()
	got, err := s.Observe(context.Background(), query)
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

func (s *served) check(runtime string) *CheckResult {
	s.t.Helper()
	got, err := s.Check(context.Background(), CheckQuery{Runtime: runtime})
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

// sampleOf is one sample of runtime by s.
func sampleOf(ctx context.Context, t *testing.T, s *Service, runtime string) (connector.Verdict, bool) {
	t.Helper()
	got, err := s.Sample(ctx, SampleQuery{Runtime: runtime})
	if err != nil {
		t.Fatal(err)
	}
	return got.Verdict, got.Taken
}

func TestNobodyJudgesUntilOneIsNamed(t *testing.T) {
	s := serve(t)
	s.judgedBy(nil)
	if got := s.probe(ProbeCommand{Host: host}); got.Refused != "SETTINGS_UNAVAILABLE" {
		t.Fatal(got)
	}
	if got := s.check("run"); got.Refused != "SETTINGS_UNAVAILABLE" || got.Evidence || len(s.owner.said()) != 0 {
		t.Fatal(got, s.owner.said())
	}
}
