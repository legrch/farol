package tunnel

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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
	return &tunnel.Probed{Executable: tunnel.Executable{Path: "/client", SHA256: "digest"}, Version: "1.0.0"}, o.err
}

func (o *owner) Verify(context.Context, tunnel.Executable) error {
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

var host = tunnel.Host{Root: "/root", Home: "/home", Temp: "/temp"}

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
	s := &served{t: t, owner: &owner{}, judge: &judge{}}
	s.client = tunnelcap.New(tunnelcap.Dependencies{Build: func(got tunnel.Host, report func(tunnel.Report)) (client.Tunnel, error) {
		if got != host {
			return nil, errors.New("another host")
		}
		s.builds++
		s.report = report
		return s.owner, nil
	}})
	s.Service = New(Dependencies{Tunnel: s.client, Timers: clock.System{}})
	s.judgedBy(s.judge)
	t.Cleanup(func() { _ = s.close() })
	return s
}

func (s *served) judgedBy(by capability.TunnelJudge) {
	s.client.Judge(by)
}

func (s *served) close() error {
	_, err := s.Close(context.Background(), CloseCommand{})
	return err
}

// owned builds the owner of the host, as the first start does.
func (s *served) owned() {
	s.t.Helper()
	if _, code := s.client.Use(host); code != "" {
		s.t.Fatal(code)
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
		got := s.observe(ObserveQuery{}).State.Revision
		if got <= last {
			t.Fatal(got, last)
		}
		last = got
	}
}

func TestQueueGivesItemsInOrderAndOnce(t *testing.T) {
	q := newQueue(clock.System{})
	if got := q.take(context.Background(), time.Millisecond); got != (item{}) {
		t.Fatal("an item from an empty queue", got)
	}
	first, second := &Done{Job: 1}, &tunnel.Report{Source: "connector-tunnel"}
	q.push(item{done: first})
	q.push(item{report: second})
	for _, want := range []item{{done: first}, {report: second}, {}} {
		if got := q.take(context.Background(), time.Millisecond); got != want {
			t.Fatal(got, want)
		}
	}
}

func TestQueueWakesAWaiter(t *testing.T) {
	q := newQueue(clock.System{})
	taken := make(chan item)
	go func() { taken <- q.take(context.Background(), time.Minute) }()
	done := &Done{Job: 1}
	q.push(item{done: done})
	if got := <-taken; got.done != done {
		t.Fatal(got)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if got := q.take(cancelled, time.Minute); got != (item{}) {
		t.Fatal(got)
	}
}
