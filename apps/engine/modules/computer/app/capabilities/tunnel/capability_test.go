package tunnel

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	tunnelclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel"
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

var at = tunnel.Host{
	Root: "/root",
	Home: "/home",
	Temp: "/temp",
}

// named is a labelled double of what the desktop named: nothing until known.
type named struct {
	home  string
	temp  string
	known *bool
}

func (n named) Facts() host.Facts {
	if n.known != nil && !*n.known {
		return host.Facts{}
	}
	return host.Facts{Told: &host.Resources{
		Home: n.home,
		Temp: n.temp,
	}}
}

type served struct {
	*Capability
	t      *testing.T
	owner  *owner
	judge  *judge
	builds int
}

func serve(t *testing.T) *served {
	t.Helper()
	s := &served{
		t:     t,
		owner: &owner{},
		judge: &judge{},
	}
	s.Capability = New(Deps{Factory: tunnelBuild(func(got tunnel.Host, _ func(tunnel.Report)) (clientport.Tunnel, error) {
		if got != at {
			return nil, errors.New("another host")
		}
		s.builds++
		return s.owner, nil
	})})
	s.Judge(s.judge)
	t.Cleanup(func() { _ = s.Shutdown(func() {}) })
	return s
}

// owned builds the owner of the host, as the first start does.
func (s *served) owned() {
	s.t.Helper()
	if code := s.Use(at).Code; code != "" {
		s.t.Fatal(code)
	}
}

func (s *served) check(runtime string) *tunnel.Check {
	s.t.Helper()
	got, err := s.Check(context.Background(), runtime)
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

// sampleOf is one sample of runtime by c.
func sampleOf(ctx context.Context, c *Capability, runtime string) (connector.Verdict, bool) {
	verdict := c.Sample(ctx, runtime)
	if verdict == nil {
		return "", false
	}
	return *verdict, true
}

func ownerOf(c *Capability, tunnelHost tunnel.Host) (clientport.Tunnel, error) {
	c.Place(tunnelHost.Root, named{
		home: tunnelHost.Home,
		temp: tunnelHost.Temp,
	})
	return c.named()
}

// The real owner, with no client running: nothing is ever spawned.
func TestAStartReachesTheOneOwnerOfItsHost(t *testing.T) {
	ctx := context.Background()
	private := t.TempDir()
	at := tunnel.Host{
		Root: private,
		Home: private,
		Temp: private,
	}
	held := New(Deps{Factory: tunnelBuild(func(tunnelHost tunnel.Host, report func(tunnel.Report)) (clientport.Tunnel, error) {
		return tunnelclient.New(tunnelclient.Config{
			Root:   tunnelHost.Root,
			Home:   tunnelHost.Home,
			Temp:   tunnelHost.Temp,
			Anchor: []string{"/no/anchor"},
			Report: report,
		})
	})})
	t.Cleanup(func() { _ = held.Shutdown(func() {}) })
	// Before an owner is built the desktop's sample is of a runtime that does not
	// answer, and so is a start's.
	if got, sampled := sampleOf(ctx, held, "generation"); !sampled || got != connector.TransportUnreachable {
		t.Fatal(got, sampled)
	}
	owner, err := ownerOf(held, at)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := ownerOf(held, at); err != nil || again != owner {
		t.Fatal("a second owner", err)
	}
	refused := func(name string, err error, got clientport.Tunnel) {
		t.Helper()
		var classified *failure.Error
		if got != nil || !errors.As(err, &classified) || classified.Kind() != failure.Refused {
			t.Fatal(name, got, err)
		}
	}
	other, err := ownerOf(held, tunnel.Host{
		Root: "/elsewhere",
		Home: private,
		Temp: private,
	})
	refused("another host", err, other)
	if got, sampled := sampleOf(ctx, held, "generation"); !sampled || got != connector.TransportUnreachable || owner.State().Running {
		t.Fatal(got, sampled)
	}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if got, sampled := sampleOf(ended, held, "generation"); sampled {
		t.Fatal("a sample for a caller that stopped waiting", got)
	}
	if err := held.Shutdown(func() {}); err != nil {
		t.Fatal(err)
	}
	late, err := ownerOf(held, at)
	refused("after the close", err, late)
}

type tunnelBuild func(tunnel.Host, func(tunnel.Report)) (clientport.Tunnel, error)

func (f tunnelBuild) Build(p clientport.BuildParams) (clientport.Tunnel, error) {
	return f(p.Host, p.Observer.Report)
}
func (tunnelBuild) Held(string) bool     { return false }
func (tunnelBuild) Unowned(string) error { return nil }
