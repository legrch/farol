package connection

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

type clientWriter func(context.Context, request.Change) connector.Recorded

func (clientWriter) Current(context.Context) *document.Object { return nil }

func (write clientWriter) Record(ctx context.Context, change request.Change) connector.Recorded {
	return write(ctx, change)
}

type helper struct {
	*world
	probe func()
	judge func()
}

func (helper) Facts() host.Facts {
	return host.Facts{Told: &host.Resources{Client: &tunnel.Executable{Path: "/fixture"}}}
}

func (h helper) Probe(context.Context, tunnel.Selection) (*tunnel.Probed, error) {
	h.note("discover")
	if h.probe != nil {
		h.probe()
	}
	return &tunnel.Probed{
		Executable: tunnel.Executable{Path: "/fixture"},
		Version:    "0.0.16",
	}, nil
}

func (h helper) SampleHealth(context.Context, string) (*tunnel.Polling, string) {
	h.note("health")
	if h.judge != nil {
		h.judge()
	}
	return &tunnel.Polling{RuntimeGeneration: "run"}, ""
}

func (h helper) Polling(context.Context, identity.Binding, *uint64, *uint64, *uint64) (*clientport.ConnectorPolling, error) {
	h.note("poll")
	return &clientport.ConnectorPolling{
		State:            "recent",
		ObservedAtMillis: 1,
	}, nil
}

func withClient(d *document.Object) *document.Object {
	return d.With("connectors.secureMcp.tunnelClient", document.New(document.Pair{
		Key:   "version",
		Value: "0.0.16",
	}))
}

func askWindow(s *Capability, w *world, typed bool) *connection.Connected {
	revision := w.document.Count("revision")
	connectCommand := ConnectCommand{
		ComputerID: first().Text("computer.computerId"),
		Revision:   revision,
		TunnelID:   "tunnel",
	}
	if typed {
		key := connector.NewSecret("fixture-key-0000000000000000000000000000")
		connectCommand.Key = &key
	}
	result := s.Connect(context.Background(), connectCommand)
	return &result
}

func TestAnOwnerStopDeliveredAheadOfAnOlderClickWins(t *testing.T) {
	w := &world{
		document: withClient(saved("tunnel")),
		stop:     capabilityport.ConnectionAnswer{Status: Refused},
	}
	s := serve(t, w)
	revision, stops := w.document.Count("revision"), uint64(0)
	s.Stop(context.Background(), StopCommand{By: connection.Owner})
	result := s.Connect(context.Background(), ConnectCommand{
		ComputerID: first().Text("computer.computerId"),
		TunnelID:   "tunnel",
		Revision:   revision,
		AfterStops: &stops,
	})
	if result.Status != Refused || result.Code != string(domain.ErrConnectorDisconnected) || slices.Contains(w.noted(), "start held") {
		t.Fatal(result, w.noted())
	}
}

func TestConnectRequiresBothWindowFields(t *testing.T) {
	for _, connectCommand := range []ConnectCommand{
		{TunnelID: "tunnel", Revision: 1},
		{TunnelID: "tunnel", ComputerID: first().Text("computer.computerId")},
	} {
		w := &world{document: withClient(saved("tunnel"))}
		result := serve(t, w).Connect(t.Context(), connectCommand)
		if result.Status != Refused || result.Code != changed {
			t.Fatal(result)
		}
		expect(t, w, "reserve", "supersede", "changing", "release", "answered")
	}
}

func TestWindowUsesOnlyTheShownRevision(t *testing.T) {
	for _, doc := range []*document.Object{nil, unreadable(), first().With("revision", 7.0)} {
		w := &world{}
		s := serve(t, w)
		w.document = doc
		rev := uint64(1)
		result := s.Connect(context.Background(), ConnectCommand{
			ComputerID: first().Text("computer.computerId"),
			Revision:   rev,
			TunnelID:   "tunnel",
		})
		if result.Status != Refused || result.Code != changed {
			t.Fatal(result)
		}
		expect(t, w, "reserve", "supersede", "changing", "release", "answered")
	}
}

func TestTheEngineChoosesTheSavedStartAndStopsOnUnknown(t *testing.T) {
	for name, row := range map[string]struct {
		doc  *document.Object
		step string
	}{
		"stopped": {saved("tunnel"), "start held"},
		"stale":   {runs("unreachable"), "repair held"},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{
				document: withClient(row.doc),
				start: capabilityport.ConnectionAnswer{
					Status: Unknown,
					Code:   "CONNECTOR_START_FAILED",
				},
			}
			s := serve(t, w)
			got := askWindow(s, w, false)
			if got.Status != Unknown || (name == "stopped" && got.Step != connection.StepSavedConnection) || (name == "stale" && got.Step != connection.StepRepair) {
				t.Fatal(got)
			}
			expect(t, w, "reserve", "supersede", "changing", row.step, "started", "release", "answered")
			view := s.Watch(context.Background(), 0)
			if view.Step != got.Step || view.Outcome != Unknown {
				t.Fatal(view)
			}
		})
	}
}

func TestAnUnknownHelperIsNeverAskedAgain(t *testing.T) {
	w := &world{document: saved("tunnel")}
	s := serve(t, w)
	s.deps.Build = helper{}
	s.deps.Discovery = helper{world: w}
	s.deps.Clients = clientWriter(func(context.Context, request.Change) connector.Recorded {
		w.note("save helper")
		return connector.Recorded{
			Status: Unknown,
			Code:   "SETTINGS_WRITE_FAILED",
		}
	})
	got := askWindow(s, w, true)
	if got.Status != Unknown || got.Step != connection.StepDiscovery || got.Code != "SETTINGS_WRITE_FAILED" {
		t.Fatal(got)
	}
	expect(t, w, "reserve", "supersede", "changing", "discover", "save helper", "release", "answered")
}

func TestDiscoveryNeedsThePublishedHelper(t *testing.T) {
	w := &world{document: saved("tunnel")}
	s := serve(t, w)
	s.deps.Build = helper{}
	s.deps.Discovery = helper{world: w}
	s.deps.Clients = clientWriter(func(_ context.Context, change request.Change) connector.Recorded {
		w.document = w.document.With("revision", *change.Revision+3)
		return connector.Recorded{
			Status:   Done,
			Document: w.document,
		}
	})
	got := askWindow(s, w, true)
	if got.Status != Unknown || got.Step != connection.StepDiscovery || got.Code != connection.CodeStep {
		t.Fatal(got)
	}
	expect(t, w, "reserve", "supersede", "changing", "discover", "release", "answered")
}

func TestAnOlderWindowCannotConnectAnotherComputerAtTheSameRevision(t *testing.T) {
	w := &world{document: withClient(saved("tunnel"))}
	s := serve(t, w)
	revision := w.document.Count("revision")
	answer := s.Connect(context.Background(), ConnectCommand{
		TunnelID:   "tunnel",
		Revision:   revision,
		ComputerID: "another",
	})
	if answer.Status != Refused || answer.Code != changed {
		t.Fatal(answer)
	}
	expect(t, w, "reserve", "supersede", "changing", "release", "answered")
}

func TestAnOwnerStopDuringStartEndsBeforeHealthEvenOnALateAnswer(t *testing.T) {
	for _, typed := range []bool{false, true} {
		late := capabilityport.ConnectionAnswer{Status: Done}
		w := &world{
			document: withClient(saved("tunnel")),
			starting: make(chan struct{}),
			late:     &late,
			stop:     capabilityport.ConnectionAnswer{Status: Done},
			stopped:  Done,
			key:      capabilityport.KeyAnswer{Status: Done},
		}
		w.saves = w.document.With("revision", float64(w.document.Count("revision")+2))
		s := serve(t, w)
		s.deps.Health = helper{world: w}
		end := make(chan *connection.Connected, 1)
		go func() { end <- askWindow(s, w, typed) }()
		select {
		case <-w.starting:
		case early := <-end:
			t.Fatal("ended before start", early, w.noted())
		}
		s.Stop(context.Background(), StopCommand{By: connection.Owner})
		answer := <-end
		if answer.Status == Done || slices.Contains(w.noted(), "health") || slices.Contains(w.noted(), "poll") {
			t.Fatal(answer, w.noted())
		}
	}
}

func TestAStopDuringTheKeyWriteAllowsOnlyItsSettlement(t *testing.T) {
	w := &world{
		document: withClient(saved("tunnel")),
		stop:     capabilityport.ConnectionAnswer{Status: Done},
		stopped:  Done,
	}
	w.saves = w.document.With("revision", float64(w.document.Count("revision")+2))
	w.key = capabilityport.KeyAnswer{Status: Done}
	s := serve(t, w)
	s.deps.Keys = interrupted{
		w: w,
		stop: func() {
			seen := s.Watch(context.Background(), 0)
			if seen.Step != connection.StepKeySaved || seen.Outcome != 0 {
				t.Fatal(seen.Step, seen.Outcome)
			}
			s.Stop(context.Background(), StopCommand{By: connection.Owner})
		},
	}
	result := askWindow(s, w, true)
	if result.Status == Done || result.Step != connection.StepConnectAdmission || slices.Contains(w.noted(), "start held") {
		t.Fatal(result, w.noted())
	}
}

type interrupted struct {
	w    *world
	stop func()
}

func (i interrupted) Configure(ctx context.Context, change capabilityport.KeyChange) capabilityport.KeyAnswer {
	i.stop()
	return i.w.Configure(ctx, change)
}

func TestARevisionChangeDuringSavingPreventsTheStart(t *testing.T) {
	w := &world{
		document: withClient(saved("tunnel")),
		key: capabilityport.KeyAnswer{
			Status:   Done,
			Document: saved("tunnel").With("revision", float64(saved("tunnel").Count("revision")+2)),
		},
	}
	w.saves = w.document.With("revision", float64(w.document.Count("revision")+3))
	s := serve(t, w)
	result := askWindow(s, w, true)
	if result.Step != connection.StepConnectAdmission || result.Status != Refused || result.Code != changed || slices.Contains(w.noted(), "start held") {
		t.Fatal(result, w.noted())
	}
}

func TestAnExplicitRecoverySkipsDiscoveryAndOnlyNamesItsOwnFence(t *testing.T) {
	w := &world{
		document: saved("tunnel").With("setup.connect.outcomeUnknown", true),
		key: capabilityport.KeyAnswer{
			Status: Refused,
			Code:   "CONNECTOR_RECOVERY_STALE",
		},
	}
	s := serve(t, w)
	doc, _ := s.saved(context.Background())
	secret := connector.NewSecret("synthetic-key-0000000000000000000000000000")
	recovery := connector.KeyRecovery{
		Revision:   doc.Revision,
		Generation: doc.Connector.Generation,
	}
	connectCommand := ConnectCommand{
		ComputerID: first().Text("computer.computerId"),
		TunnelID:   "tunnel",
		Revision:   doc.Revision,
		Key:        &secret,
		Recovery:   &recovery,
	}
	got := s.Connect(context.Background(), connectCommand)
	if got.Status != Refused || got.Step != connection.StepKeySaved || got.Code != "CONNECTOR_RECOVERY_STALE" {
		t.Fatal(got)
	}
	expect(t, w, "reserve", "supersede", "changing", "key tunnel", "release", "answered")
	recovery.Revision++
	got = s.Connect(context.Background(), connectCommand)
	if got.Status != Refused || got.Step != connection.StepKeyAdmission {
		t.Fatal(got)
	}
}

func TestStopDuringDiscoveryAndStaleDiscoveryEndBeforeSaving(t *testing.T) {
	for _, stop := range []bool{true, false} {
		w := &world{
			document: saved("tunnel"),
			stop:     capabilityport.ConnectionAnswer{Status: Done},
			stopped:  Done,
		}
		s := serve(t, w)
		s.deps.Build = helper{}
		s.deps.Discovery = helper{
			world: w,
			probe: func() {
				shown := s.Watch(context.Background(), 0)
				if shown.Step != connection.StepDiscovery || shown.Outcome != 0 {
					t.Fatal(shown)
				}
				if stop {
					s.Stop(context.Background(), StopCommand{By: connection.Owner})
				} else {
					w.document = w.document.With("revision", 9.0)
				}
			},
		}
		s.deps.Clients = clientWriter(func(context.Context, request.Change) connector.Recorded {
			if stop {
				t.Fatal("saved after Stop")
			}
			return connector.Recorded{
				Status: Refused,
				Code:   changed,
			}
		})
		got := askWindow(s, w, true)
		if got.Step != connection.StepDiscovery || got.Status != Refused {
			t.Fatal(got)
		}
		if slices.Contains(w.noted(), "key tunnel") || slices.Contains(w.noted(), "start held") {
			t.Fatal(w.noted())
		}
	}
}

func TestAReplacementWaitsForItsOwnConfirmedStop(t *testing.T) {
	for _, row := range []struct {
		status  Status
		code    string
		settles bool
	}{
		{Done, "", false},
		{Refused, "", false},
		{Unknown, string(domain.ErrConnectorStopUnconfirmed), true},
		{Unknown, clientport.TunnelEarlierClient, true},
		{Unknown, string(domain.ErrConnectorUnknown), false},
	} {
		halt := row.status
		w := &world{
			document: withClient(runs("ready")),
			stop: capabilityport.ConnectionAnswer{
				Status: halt,
				Code:   row.code,
			},
			stopped: Done,
			key: capabilityport.KeyAnswer{
				Status: Unknown,
				Code:   "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
			},
		}
		s := serve(t, w)
		w.recording = func() {
			w.document = withClient(saved("tunnel")).With("revision", w.document.Count("revision")+4)
		}
		got := askWindow(s, w, true)
		if got.StopSettles != row.settles {
			t.Fatal(got)
		}
		if halt != Done && (got.Step != connection.StepStopping || got.Status != halt) {
			t.Fatal(got)
		}
		if halt == Done && (got.Step != connection.StepKeySaved || got.Status != Unknown) {
			t.Fatal(got, w.noted())
		}
		calls := w.noted()
		if slices.Contains(calls, "key tunnel") != (halt == Done) || slices.Contains(calls, "start held") {
			t.Fatal(calls)
		}
	}
}

func TestCurrentRuntimeOnlyChecksItsOwnSession(t *testing.T) {
	for _, disconnect := range []bool{false, true} {
		w := &world{
			document: withClient(runs("ready")),
			stop:     capabilityport.ConnectionAnswer{Status: Done},
			stopped:  Done,
		}
		w.state = connector.Process{
			Running: true,
			Runtime: "run",
			Session: connector.Session{Open: true},
		}
		s := serve(t, w)
		fake := helper{
			world: w,
			judge: func() {
				if disconnect {
					s.Stop(context.Background(), StopCommand{By: connection.Owner})
				}
			},
		}
		s.deps.Health, s.deps.Counters = fake, fake
		got := askWindow(s, w, false)
		if disconnect {
			if got.Status != Refused || slices.Contains(w.noted(), "poll") {
				t.Fatal(got, w.noted())
			}
		} else {
			if got.Status != Done || got.Polling == nil || got.Polling.ComputerGeneration != w.document.Count("computer.generation") || got.Polling.State != "recent" {
				t.Fatal(got, w.noted())
			}
			expect(t, w, "reserve", "supersede", "changing", "health", "poll", "release", "answered")
		}
	}
}

func TestConnectRefusesAnUnfencedRecoveryBeforeStopping(t *testing.T) {
	w := &world{document: withClient(runs("ready"))}
	s := serve(t, w)
	held, _ := s.saved(t.Context())
	command := windowCommand()
	command.Revision = held.Revision
	command.Recovery = &connector.KeyRecovery{
		Generation: held.Connector.Generation,
		Revision:   held.Revision,
	}
	got := s.Connect(t.Context(), command)
	if got.Status != Refused || got.Code != "CONNECTOR_RECOVERY_STALE" || got.Step != connection.StepKeyAdmission {
		t.Fatal(got)
	}
	expect(t, w, "reserve", "supersede", "changing", "release", "answered")
}

func TestConnectStartsFromTheRevisionCustodyPublished(t *testing.T) {
	w := &world{
		document: withClient(saved("tunnel")).With("setup.connect.outcomeUnknown", true),
		key:      capabilityport.KeyAnswer{Status: Done},
		start:    capabilityport.ConnectionAnswer{Status: Done},
	}
	s := serve(t, w)
	held, _ := s.saved(t.Context())
	command := windowCommand()
	command.Revision = held.Revision
	command.Recovery = &connector.KeyRecovery{
		Generation: held.Connector.Generation,
		Revision:   held.Revision,
	}
	w.saves = withClient(runs("ready")).With("revision", held.Revision+3)
	w.key.Document = w.saves
	w.state = connector.Process{
		Running: true,
		Runtime: "run",
		Session: connector.Session{Open: true},
	}
	fake := helper{world: w}
	s.deps.Health, s.deps.Counters = fake, fake
	got := s.Connect(t.Context(), command)
	if got.Status != Done || got.Polling == nil || !slices.Contains(w.noted(), "repair held") {
		t.Fatal(got, w.noted())
	}
}

func TestConnectDiscardsPollingAfterTheSavedOrLiveConnectionChanges(t *testing.T) {
	for name, replace := range map[string]func(*world){
		"revision": func(w *world) { w.document = w.document.With("revision", w.document.Count("revision")+1) },
		"session":  func(w *world) { w.state.Session.Binding.RuntimeID = "next" },
		"exit":     func(w *world) { w.state.Ended = true },
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{document: withClient(runs("ready"))}
			w.state = connector.Process{
				Running: true,
				Runtime: "run",
				Session: connector.Session{Open: true},
			}
			s := serve(t, w)
			fake := helper{
				world: w,
				judge: func() { w.set(func() { replace(w) }) },
			}
			s.deps.Health, s.deps.Counters = fake, fake
			got := askWindow(s, w, false)
			if got.Status != Refused || got.Code != string(domain.ErrConnectorAppChanged) || got.Polling != nil {
				t.Fatal("late polling escaped", got)
			}
			expect(t, w, "reserve", "supersede", "changing", "health", "poll", "release", "answered")
		})
	}
}

// A read can present a different runtime at the same document revision.
type refreshedRecords struct {
	*world
	reads int
}

func (r *refreshedRecords) Current(ctx context.Context) *document.Object {
	r.reads++
	if r.reads == 1 {
		return r.world.Current(ctx)
	}
	return withClient(runs("unreachable"))
}

func TestStartUsesTheLastReadForRepair(t *testing.T) {
	w := &world{
		document: withClient(saved("tunnel")),
		start: capabilityport.ConnectionAnswer{
			Status: Unknown,
			Code:   "CONNECTOR_START_FAILED",
		},
	}
	s := serve(t, w)
	records := &refreshedRecords{world: w}
	s.deps.Records = records
	got := askWindow(s, w, false)
	if got.Status != Unknown || got.Step != connection.StepSavedConnection || records.reads != 2 {
		t.Fatal(got, records.reads)
	}
	expect(t, w, "reserve", "supersede", "changing", "repair held", "started", "release", "answered")
}
