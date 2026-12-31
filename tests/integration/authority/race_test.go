// A change of the authority and a start of the connector at the same moment:
// both real owners over the real slot, the real settings file and the real
// launch root. Only the tunnel client, the session and the key are stood in for.
package authority_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	owner "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/start"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	tunneldomain "github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	store "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// racing is what serves the connector, as both owners reach it. It says so where
// a change is made while something serves, and the other way round.
type racing struct {
	mu                         sync.Mutex
	serving, running, changing bool
	binding                    *connectorwire.Binding
	crossed                    []string
	// configuring runs while the client of a start is configured.
	configuring func()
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
		r.binding = &connectorwire.Binding{BuildID: buildID, ProfileID: "profile", BackendGeneration: "backend",
			RuntimeID: request.RuntimeID, ConnectorGeneration: "1"}
	})
	// Each launch has a contract of its own.
	return capability.Opened{LaunchFile: "/controlled/launch.json", LaunchSHA256: request.IntentDigest}, nil
}
func (r *racing) Binding() (connectorwire.Binding, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.binding == nil {
		return connectorwire.Binding{}, false
	}
	return *r.binding, true
}
func (r *racing) LimitReached(context.Context) (time.Time, bool) { return time.Time{}, false }
func (r *racing) Last() connector.Session {
	binding, open := r.Binding()
	return connector.Session{Binding: binding, Open: open}
}
func (r *racing) Close(context.Context, capability.CloseOrder) (connector.Closure, error) {
	closure := connector.Closure{}
	r.set(func() {
		if r.binding != nil {
			closure = connector.Closure{Closed: true, Binding: *r.binding, Recovery: "settled"}
		}
		r.binding, r.serving = nil, false
	})
	return closure, nil
}

type racingTunnel struct{ *racing }

func (racingTunnel) Probe(context.Context, tunneldomain.Selection) (*tunneldomain.Probed, error) {
	return nil, errSynthetic
}
func (racingTunnel) Verify(context.Context, tunneldomain.Executable) error { return nil }
func (r racingTunnel) Configure(context.Context, client.TunnelConfiguration) error {
	r.serves("configure")
	if r.configuring != nil {
		r.configuring()
	}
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
func (r racingTunnel) State() tunneldomain.State {
	r.mu.Lock()
	defer r.mu.Unlock()
	return tunneldomain.State{Running: r.running}
}

// The facts of a desktop with nothing under way, a key and an empty journal.
func (*racing) Facts() host.Facts              { return host.Facts{} }
func (*racing) QuietForUpdate() (func(), bool) { return func() {}, true }
func (*racing) Fence() *connector.FenceRecovery {
	return &connector.FenceRecovery{Status: "reconciled"}
}
func (*racing) Resources(context.Context) (client.TunnelResources, error) {
	return client.TunnelResources{Executable: "/controlled/Farol", Directory: "/controlled/resources"}, nil
}
func (*racing) Reference(context.Context) (string, bool, error) {
	return "file:/controlled/key", true, nil
}
func (*racing) Clear(context.Context) error { return nil }
func (*racing) TransitionStatus(context.Context) (journal.Custody, error) {
	return journal.Custody{Delivery: "not_recorded"}, nil
}

type idleJournal struct{ capability.OriginalStops }

func (idleJournal) Status(context.Context) (journal.StopLedger, error) {
	return journal.StopLedger{}, nil
}
func (idleJournal) ForgetReleasedStop(context.Context) error { return nil }

// around is both real owners over one settings file whose connector is stopped.
type around struct {
	*racing
	saved   *owner.Capability
	records *owner.Capability
	changes *authoritycap.Capability
	// reservation is the one holder of a change.
	reservation *reservationcap.Capability
	stops       lateStops
}

func composed(t *testing.T) *around {
	t.Helper()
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
	a := &around{racing: &racing{}}
	a.saved = owner.New(owner.Dependencies{Documents: file, NewID: name, Tasks: unselected{}, Models: models,
		Publication: func(ctx context.Context) (func(), string) {
			return a.reservation.HoldPublication(ctx)
		}})
	_ = a.saved.Initialize(context.Background(), false)
	must(t, err)

	world, slot, lifecycle := a.racing, new(admission.Slot), launchRoot(t, root)
	tunnel := racingTunnel{world}
	a.reservation = reservationcap.New(reservationcap.Dependencies{Desktop: world, Slot: slot, Stops: idleJournal{}, Starts: &a.stops,
		Records: a.saved})
	a.changes = authoritycap.New(authoritycap.Dependencies{Records: a.saved, Stops: idleJournal{}, Continuity: world, Reservation: a.reservation,
		Lifecycle: lifecycle, Starts: &a.stops, Session: world, Slot: slot, Ended: func(bool) {},
		Desktop: world, Changes: owner.Changes{Settings: a.saved}, Commanded: func(context.Context, bool) {}, Now: time.Now, NewID: name})
	a.records = a.saved
	a.stops.Capability = start.New(start.Dependencies{Records: a.records, Reservation: a.reservation, Slot: slot,
		Stops: idleJournal{}, Lifecycle: lifecycle, Session: world, Tunnel: tunnel, Keys: world, Desktop: world, Recovery: world,
		Log: unlogged{}, BuildID: buildID, Now: time.Now, NewID: name, RowID: name})
	return a
}

// unselected is what running Tasks were given, which no change here moves.
type unselected struct{ peer.DocumentTasks }

func (unselected) Changed(context.Context, *document.Object, *document.Object) (bool, error) {
	return false, nil
}

// approval counts what is withdrawn and published, and runs withdrawing inside
// each withdrawal.
type approval struct {
	withdrawing          func()
	withdrawn, published int
}

func (*approval) Amend(context.Context, *document.Object, *settings.Controls) (bool, error) {
	return false, nil
}

func (*approval) Served() settings.Served    { return settings.Served{Kind: settings.ServedNone} }
func (*approval) Hold(context.Context) error { return nil }
func (a *approval) Withdraw(context.Context) (peer.DocumentPublisher, error) {
	a.withdrawn++
	if a.withdrawing != nil {
		a.withdrawing()
	}
	return a, nil
}
func (a *approval) Publish(context.Context, *document.Object, *settings.Controls) (bool, error) {
	a.published++
	return true, nil
}

// The preview of a file publishes the approval again, and the core of a
// connector serves only the publication its session was opened with. Whichever of
// the two comes first, the other is refused having withdrawn and opened nothing.
func TestAPreviewsPublicationAndAStartNeverCross(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := composed(t)
	served := &approval{}
	owner.Attach(a.saved, served)
	methods, err := invocation.Open(bind.Settings(a.saved, settingsrpc.Claims()))
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	publishes := func() string {
		t.Helper()
		asked++
		out, err := methods["computer.settings.document.publish"].Handle(ctx, envelope.Request{
			OperationID: fmt.Sprintf("publish-%d", asked), Body: []byte(`{}`)})
		must(t, err)
		var answer wire.SettingsDocumentAnswer
		must(t, json.Unmarshal(out.Data, &answer))
		if answer.Code != nil {
			return answer.Status + " " + *answer.Code
		}
		return answer.Status
	}
	starts := func() string {
		t.Helper()
		began := a.stops.Start(ctx, capability.ConnectionStart{})
		must(t, err)
		if began.Status == connector.RecordDone {
			return "done"
		}
		return began.Code
	}

	beside := ""
	a.configuring = func() { beside = publishes() }
	if got := starts(); got != "done" {
		t.Fatal("the start beside a preview:", got)
	}
	if beside != "refused CONNECTOR_STOP_REQUIRED" {
		t.Fatal("a preview while the client is configured:", beside)
	}
	if got := publishes(); got != "refused CONNECTOR_STOP_REQUIRED" {
		t.Fatal("a preview while the connector runs:", got)
	}
	if served.withdrawn != 0 || served.published != 0 {
		t.Fatalf("under the connector %d withdrawn, %d published", served.withdrawn, served.published)
	}
	if stopped := a.stops.Stop(ctx, capability.ConnectionStop{Owner: true}); stopped.Status != connector.RecordDone {
		t.Fatal(stopped, err)
	}
	if withdrawn := a.records.Record(ctx, request.Stopped(connector.Stop{Purpose: connector.StopRequested}, time.Now())); withdrawn.Status != connector.RecordDone {
		t.Fatal(withdrawn.Code)
	}

	a.configuring = func() { t.Error("a start beside a preview went on") }
	served.withdrawing = func() { beside = starts() }
	if got := publishes(); got != "done" || served.withdrawn != 1 || served.published != 1 {
		t.Fatal("a preview over a stopped connector:", got, served.withdrawn, served.published)
	}
	if _, opened := a.Binding(); beside != "AUTHORITY_CHANGE_IN_PROGRESS" || opened {
		t.Fatal("a start while the approval is published:", beside, opened)
	}
	a.configuring = nil
	if got := starts(); got != "done" {
		t.Fatal("the start after a preview:", got)
	}
}

func TestAChangeAndAStartAtTheSameMomentNeverRunTogether(t *testing.T) {
	t.Parallel()
	const rounds = 200
	ctx := context.Background()
	world := composed(t)
	saved, records, changes, stops := world.saved, world.records, world.changes, &world.stops

	made, started := 0, 0
	for round := range rounds {
		text := fmt.Sprintf(`"name":"Round %d"`, round)
		value, err := document.Decode([]byte(`{"kind":"computer.rename",` + text + `}`))
		must(t, err)
		command, _ := value.(*document.Object)
		rename, err := owner.Changes{Settings: saved}.Applied(authority.Change{Kind: "rename",
			Now: "2026-12-23T00:00:00.000Z", Input: []byte("{" + text + "}")})
		must(t, err)

		var change *authoritycap.ChangeResult
		var began capability.ConnectionAnswer
		var both sync.WaitGroup
		gun := make(chan struct{})
		// The head start moves from one side to the other, so that the two meet
		// at every step of each.
		lead := time.Duration(round%20-10) * 3 * time.Millisecond
		both.Go(func() {
			<-gun
			time.Sleep(lead)
			change, _ = (authoritycap.Writer{Authority: changes, Apply: func(ctx context.Context) (connector.Recorded, error) {
				world.set(func() {
					world.changing = true
					if world.serving || world.running {
						world.crossed = append(world.crossed, "a change beside a served connector")
					}
				})
				defer world.set(func() { world.changing = false })
				return rename(ctx)
			}}).Change(ctx, authoritycap.ChangeCommand{Command: command})
		})
		both.Go(func() {
			<-gun
			time.Sleep(-lead)
			began = stops.Start(ctx, capability.ConnectionStart{})
		})
		close(gun)
		both.Wait()

		if len(world.crossed) != 0 {
			t.Fatal(round, world.crossed)
		}
		if change.Status == authoritycap.Unknown || began.Status == connector.RecordUnknown {
			t.Fatal(round, change.Status, change.Code, began.Status, began.Code)
		}
		if change.Status == authoritycap.Done {
			made++
		}
		if began.Status == connector.RecordDone {
			started++
			// What started serves what is approved now.
			if now := records.Current(ctx).Count("computer.generation"); began.Evidence.ComputerGeneration != now {
				t.Fatal(round, "serves generation", began.Evidence.ComputerGeneration, "of", now)
			}
		}
		if stopped := stops.Stop(ctx, capability.ConnectionStop{Owner: true}); stopped.Status != connector.RecordDone {
			t.Fatal(round, stopped, err)
		}
		if withdrawn := records.Record(ctx, request.Stopped(connector.Stop{Purpose: connector.StopRequested}, time.Now())); withdrawn.Status != connector.RecordDone {
			t.Fatal(round, withdrawn.Code)
		}
	}
	t.Logf("of %d rounds %d changes and %d starts were made", rounds, made, started)
	if made == 0 || started == 0 {
		t.Fatal("one side never won", made, started)
	}
}

// lateStops is the owner of the starts, composed after the owner that asks it.
type lateStops struct{ *start.Capability }
