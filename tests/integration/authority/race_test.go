// A change of the authority and a start of the connector at the same moment:
// both real owners over the real slot, the real settings file and the real
// launch root. Only the tunnel client, the session and the key are stood in for.
package authority_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	service "github.com/legrch/farol/modules/computer/app/services/authority"
	owner "github.com/legrch/farol/modules/computer/app/services/settings"
	"github.com/legrch/farol/modules/computer/app/services/start"
	adapter "github.com/legrch/farol/modules/computer/desktop/authority"
	"github.com/legrch/farol/modules/computer/desktop/policy"
	starting "github.com/legrch/farol/modules/computer/desktop/start"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/document"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/modules/computer/infra/admission"
	store "github.com/legrch/farol/modules/computer/infra/repos/settings"
)

// racing is what serves the connector, as both owners reach it. It says so where
// a change is made while something serves, and the other way round.
type racing struct {
	repo.VerificationReceipt

	mu                         sync.Mutex
	serving, running, changing bool
	binding                    *connector.Binding
	crossed                    []string
}

func (r *racing) set(change func()) { r.mu.Lock(); defer r.mu.Unlock(); change() }

// serves marks one step of a start.
func (r *racing) serves(step string) {
	r.set(func() {
		if r.changing {
			r.crossed = append(r.crossed, step+" beside a change")
		}
	})
}

func (r *racing) Open(_ context.Context, request capability.OpenRequest) (capability.Opened, error) {
	r.serves("open")
	r.set(func() {
		r.serving = true
		r.binding = &connector.Binding{BuildID: buildID, ProfileID: "profile", BackendGeneration: "backend",
			RuntimeID: request.RuntimeID, ConnectorGeneration: "1"}
	})
	// Each launch has a contract of its own.
	return capability.Opened{LaunchFile: "/controlled/launch.json", LaunchSHA256: request.IntentDigest}, nil
}
func (r *racing) Binding() (connector.Binding, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.binding == nil {
		return connector.Binding{}, false
	}
	return *r.binding, true
}
func (r *racing) LimitReached(context.Context) (time.Time, bool) { return time.Time{}, false }
func (r *racing) Last() connector.Session {
	binding, open := r.Binding()
	return connector.Session{Binding: binding, Open: open}
}
func (r *racing) Close(context.Context, capability.CloseOrder) (capability.SessionClosure, error) {
	closure := capability.SessionClosure{}
	r.set(func() {
		if r.binding != nil {
			closure = capability.SessionClosure{Closed: true, Binding: *r.binding, Recovery: "settled"}
		}
		r.binding, r.serving = nil, false
	})
	return closure, nil
}

type racingTunnel struct{ *racing }

func (racingTunnel) Probe(context.Context, client.TunnelSelection) (*client.TunnelProbed, error) {
	return nil, errSynthetic
}
func (racingTunnel) Verify(context.Context, client.TunnelExecutable) error { return nil }
func (r racingTunnel) Configure(context.Context, client.TunnelConfiguration) error {
	r.serves("configure")
	return nil
}
func (r racingTunnel) Doctor(context.Context, client.TunnelDoctor) error {
	r.serves("doctor")
	return nil
}
func (r racingTunnel) Start(ctx context.Context, asked client.TunnelStart) (*client.TunnelStarted, error) {
	if err := asked.Confirm(ctx); err != nil {
		return nil, err
	}
	r.serves("start")
	r.set(func() { r.running = true })
	return &client.TunnelStarted{Outcome: client.TunnelReady, RuntimeGeneration: buildID}, nil
}
func (r racingTunnel) Stop() error { r.set(func() { r.running = false }); return nil }
func (racingTunnel) Closing(bool)  {}
func (r racingTunnel) State() client.TunnelState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return client.TunnelState{Running: r.running}
}

// The facts of a desktop with nothing under way, a key and an empty journal.
func (*racing) Closed() bool        { return false }
func (*racing) AgentActive() bool   { return false }
func (*racing) SetAgentActive(bool) {}
func (*racing) Configuring() bool   { return false }
func (*racing) Fresh() bool         { return false }
func (*racing) Fence() *connector.FenceRecovery {
	return &connector.FenceRecovery{Status: "reconciled"}
}
func (*racing) Resources(context.Context) (client.TunnelMCP, error) {
	return client.TunnelMCP{Electron: "/controlled/Farol", Entry: "/controlled/entry"}, nil
}
func (*racing) Reference(context.Context) (string, bool, error) {
	return "file:/controlled/key", true, nil
}
func (*racing) Clear(context.Context) error           { return nil }
func (*racing) Pending(context.Context) (bool, error) { return false, nil }

type idleJournal struct{ capability.OriginalStops }

func (idleJournal) Status(context.Context) (journal.StopLedger, error) {
	return journal.StopLedger{}, nil
}
func (idleJournal) ForgetReleasedStop(context.Context) error { return nil }

func TestAChangeAndAStartAtTheSameMomentNeverRunTogether(t *testing.T) {
	t.Parallel()
	const rounds = 200
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.Mkdir(filepath.Join(root, "launch"), 0o700))
	must(t, os.Mkdir(filepath.Join(root, "state"), 0o700))
	for _, c := range load(t, "connector-start-cases.json") {
		if c.Name == "document stopped" {
			must(t, os.WriteFile(filepath.Join(root, "state", "config.json"), []byte(c.Text), 0o600))
		}
	}
	file, err := store.Open(filepath.Join(root, "state"))
	must(t, err)
	var ids sync.Mutex
	named := 0
	name := func() string {
		ids.Lock()
		defer ids.Unlock()
		named++
		return fmt.Sprintf("00000000-0000-4000-8000-%012d", named)
	}
	saved := owner.New(owner.Dependencies{Documents: file, NewID: name})
	_, err = saved.Initialize(ctx, owner.InitializeCommand{})
	must(t, err)

	world, slot, lifecycle := &racing{}, new(admission.Slot), launchRoot(t, root)
	tunnel := racingTunnel{world}
	var stops lateStops
	changes := service.New(service.Dependencies{Records: adapter.Records{Settings: saved}, Stops: idleJournal{}, Continuity: world,
		Lifecycle: lifecycle, Connector: adapter.Connector{Tunnel: tunnel, Slot: slot, Session: world, Starts: &stops},
		Receipts: world, Desktop: world, Now: time.Now, NewID: name})
	records := starting.Records{Settings: saved}
	stops.Service = start.New(start.Dependencies{Records: records, Reservation: starting.Reservation{Authority: changes}, Slot: slot,
		Stops: idleJournal{}, Lifecycle: lifecycle, Session: world, Tunnel: tunnel, Keys: world, Receipts: world, Desktop: world,
		Log: unlogged{}, BuildID: buildID, Now: time.Now, NewID: name})

	made, started := 0, 0
	for round := range rounds {
		text := fmt.Sprintf(`"name":"Round %d"`, round)
		value, err := document.Decode([]byte(`{"kind":"computer.rename",` + text + `}`))
		must(t, err)
		command, _ := value.(*document.Object)
		rename, err := policy.Document{Owner: saved}.Applied(wire.SettingsDocumentChange{Kind: "rename",
			Now: "2026-12-23T00:00:00.000Z", Input: "{" + text + "}"})
		must(t, err)

		var change *service.ChangeResult
		var began *start.StartResult
		var both sync.WaitGroup
		gun := make(chan struct{})
		// The head start moves from one side to the other, so that the two meet
		// at every step of each.
		lead := time.Duration(round%20-10) * 3 * time.Millisecond
		both.Go(func() {
			<-gun
			time.Sleep(lead)
			change, _ = changes.Change(ctx, service.ChangeCommand{Command: command,
				Apply: func(ctx context.Context) (capability.Recorded, error) {
					world.set(func() {
						world.changing = true
						if world.serving || world.running {
							world.crossed = append(world.crossed, "a change beside a served connector")
						}
					})
					defer world.set(func() { world.changing = false })
					return rename(ctx)
				}})
		})
		both.Go(func() {
			<-gun
			time.Sleep(-lead)
			began, _ = stops.Start(ctx, start.StartCommand{})
		})
		close(gun)
		both.Wait()

		if len(world.crossed) != 0 {
			t.Fatal(round, world.crossed)
		}
		if change.Status == service.Unknown || began.Status == start.Unknown {
			t.Fatal(round, change.Status, change.Code, began.Status, began.Code)
		}
		if change.Status == service.Done {
			made++
		}
		if began.Status == start.Done {
			started++
			// What started serves what is approved now.
			if now := records.Current(ctx).Count("computer.generation"); began.Evidence.ComputerGeneration != now {
				t.Fatal(round, "serves generation", began.Evidence.ComputerGeneration, "of", now)
			}
		}
		if stopped, err := stops.Stop(ctx, start.StopCommand{Owner: true}); err != nil || stopped.Status != start.Done {
			t.Fatal(round, stopped, err)
		}
		if withdrawn := records.Stopped(ctx, connector.Stop{Purpose: connector.StopRequested}, time.Now()); withdrawn.Status != capability.RecordDone {
			t.Fatal(round, withdrawn.Code)
		}
	}
	t.Logf("of %d rounds %d changes and %d starts were made", rounds, made, started)
	if made == 0 || started == 0 {
		t.Fatal("one side never won", made, started)
	}
}

// lateStops is the owner of the starts, composed after the owner that asks it.
type lateStops struct{ *start.Service }
