package connection

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

type clientWriter func(context.Context, connector.ClientSelection, uint64) connector.Recorded

func (write clientWriter) SaveClient(ctx context.Context, selection connector.ClientSelection, revision uint64) connector.Recorded {
	return write(ctx, selection, revision)
}

type helper struct {
	*world
	probe func()
	judge func()
}

func (helper) Shipped() *tunnel.Executable {
	return &tunnel.Executable{Path: "/fixture"}
}

func (h helper) Probe(context.Context, tunnel.Selection) (*tunnel.Probed, error) {
	h.note("discover")
	if h.probe != nil {
		h.probe()
	}
	return &tunnel.Probed{Executable: tunnel.Executable{Path: "/fixture"}, Version: "0.0.16"}, nil
}

func (h helper) SampleHealth(context.Context, string) (*tunnel.Polling, string) {
	h.note("health")
	if h.judge != nil {
		h.judge()
	}
	return &tunnel.Polling{RuntimeGeneration: "run"}, ""
}

func (h helper) ReadPolling(context.Context, wire.Binding, *tunnel.Polling) (string, uint64, error) {
	h.note("poll")
	return "recent", 1, nil
}

func withClient(d *document.Object) *document.Object {
	return d.With("connectors.secureMcp.tunnelClient", document.New(document.Pair{Key: "version", Value: "0.0.16"}))
}

func askWindow(s *Service, w *world, typed bool) *ConnectResult {
	revision := w.document.Count("revision")
	request := ConnectCommand{ComputerID: first().Text("computer.computerId"), Revision: revision, TunnelID: "tunnel"}
	if typed {
		key := connector.NewSecret("fixture-key-0000000000000000000000000000")
		request.Key = &key
	}
	result, _ := s.Connect(context.Background(), request)
	return result
}

func TestAnOwnerStopDeliveredAheadOfAnOlderClickWins(t *testing.T) {
	w := &world{document: withClient(saved("tunnel")), stop: capability.ConnectionAnswer{Status: Refused}}
	s := serve(t, w)
	revision, stops := w.document.Count("revision"), uint64(0)
	_, _ = s.Stop(context.Background(), StopCommand{By: Owner})
	result, _ := s.Connect(context.Background(), ConnectCommand{ComputerID: first().Text("computer.computerId"), TunnelID: "tunnel", Revision: revision, AfterStops: &stops})
	if result.Status != Refused || result.Code != string(connector.RefusedDisconnected) || slices.Contains(w.noted(), "start held") {
		t.Fatal(result, w.noted())
	}
}

func TestConnectRequiresBothWindowFields(t *testing.T) {
	for _, request := range []ConnectCommand{
		{TunnelID: "tunnel", Revision: 1},
		{TunnelID: "tunnel", ComputerID: first().Text("computer.computerId")},
	} {
		w := &world{document: withClient(saved("tunnel"))}
		result, _ := serve(t, w).Connect(t.Context(), request)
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
		result, _ := s.Connect(context.Background(), ConnectCommand{ComputerID: first().Text("computer.computerId"), Revision: rev, TunnelID: "tunnel"})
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
			w := &world{document: withClient(row.doc), start: capability.ConnectionAnswer{Status: Unknown, Code: "CONNECTOR_START_FAILED"}}
			s := serve(t, w)
			got := askWindow(s, w, false)
			if got.Status != Unknown || (name == "stopped" && got.Step != savedConnection) || (name == "stale" && got.Step != repair) {
				t.Fatal(got)
			}
			expect(t, w, "reserve", "supersede", "changing", row.step, "started", "release", "answered")
			view, _ := s.Watch(context.Background(), WatchQuery{})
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
	s.deps.Clients = clientWriter(func(context.Context, connector.ClientSelection, uint64) connector.Recorded {
		w.note("save helper")
		return connector.Recorded{Status: Unknown, Code: "SETTINGS_WRITE_FAILED"}
	})
	got := askWindow(s, w, true)
	if got.Status != Unknown || got.Step != discovery || got.Code != "SETTINGS_WRITE_FAILED" {
		t.Fatal(got)
	}
	expect(t, w, "reserve", "supersede", "changing", "discover", "save helper", "release", "answered")
}

func TestDiscoveryNeedsThePublishedHelper(t *testing.T) {
	w := &world{document: saved("tunnel")}
	s := serve(t, w)
	s.deps.Build = helper{}
	s.deps.Discovery = helper{world: w}
	s.deps.Clients = clientWriter(func(_ context.Context, _ connector.ClientSelection, revision uint64) connector.Recorded {
		w.document = w.document.With("revision", float64(revision+1))
		return connector.Recorded{Status: Done}
	})
	got := askWindow(s, w, true)
	if got.Status != Unknown || got.Step != discovery || got.Code != codeStep {
		t.Fatal(got)
	}
	expect(t, w, "reserve", "supersede", "changing", "discover", "release", "answered")
}

func TestAnOlderWindowCannotConnectAnotherComputerAtTheSameRevision(t *testing.T) {
	w := &world{document: withClient(saved("tunnel"))}
	s := serve(t, w)
	revision := w.document.Count("revision")
	answer, _ := s.Connect(context.Background(), ConnectCommand{TunnelID: "tunnel", Revision: revision, ComputerID: "another"})
	if answer.Status != Refused || answer.Code != changed {
		t.Fatal(answer)
	}
	expect(t, w, "reserve", "supersede", "changing", "release", "answered")
}

func TestAnOwnerStopDuringStartEndsBeforeHealthEvenOnALateAnswer(t *testing.T) {
	for _, typed := range []bool{false, true} {
		late := capability.ConnectionAnswer{Status: Done}
		w := &world{document: withClient(saved("tunnel")), starting: make(chan struct{}), late: &late, stop: capability.ConnectionAnswer{Status: Done}, stopped: Done, key: capability.KeyAnswer{Status: Done}}
		w.saves = w.document.With("revision", float64(w.document.Count("revision")+2))
		s := serve(t, w)
		s.deps.Health = helper{world: w}
		end := make(chan *ConnectResult, 1)
		go func() { end <- askWindow(s, w, typed) }()
		select {
		case <-w.starting:
		case early := <-end:
			t.Fatal("ended before start", early, w.noted())
		}
		_, _ = s.Stop(context.Background(), StopCommand{By: Owner})
		answer := <-end
		if answer.Status == Done || slices.Contains(w.noted(), "health") || slices.Contains(w.noted(), "poll") {
			t.Fatal(answer, w.noted())
		}
	}
}

func TestAStopDuringTheKeyWriteAllowsOnlyItsSettlement(t *testing.T) {
	w := &world{document: withClient(saved("tunnel")), stop: capability.ConnectionAnswer{Status: Done}, stopped: Done}
	w.saves = w.document.With("revision", float64(w.document.Count("revision")+2))
	w.key = capability.KeyAnswer{Status: Done}
	s := serve(t, w)
	s.deps.Keys = interrupted{w: w, stop: func() {
		seen, _ := s.Watch(context.Background(), WatchQuery{})
		if seen.Step != KeySaved || seen.Outcome != 0 {
			t.Fatal(seen.Step, seen.Outcome)
		}
		_, _ = s.Stop(context.Background(), StopCommand{By: Owner})
	}}
	result := askWindow(s, w, true)
	if result.Status == Done || result.Step != connectAdmission || slices.Contains(w.noted(), "start held") {
		t.Fatal(result, w.noted())
	}
}

type interrupted struct {
	w    *world
	stop func()
}

func (i interrupted) Configure(ctx context.Context, change capability.KeyChange) capability.KeyAnswer {
	i.stop()
	return i.w.Configure(ctx, change)
}

func TestARevisionChangeDuringSavingPreventsTheStart(t *testing.T) {
	w := &world{document: withClient(saved("tunnel")), key: capability.KeyAnswer{Status: Done}}
	w.saves = w.document.With("revision", float64(w.document.Count("revision")+3))
	s := serve(t, w)
	result := askWindow(s, w, true)
	if result.Step != connectAdmission || result.Status != Refused || result.Code != changed || slices.Contains(w.noted(), "start held") {
		t.Fatal(result, w.noted())
	}
}

func TestAnExplicitRecoverySkipsDiscoveryAndOnlyNamesItsOwnFence(t *testing.T) {
	w := &world{document: saved("tunnel").With("setup.connect.outcomeUnknown", true), key: capability.KeyAnswer{Status: Refused, Code: "CONNECTOR_RECOVERY_STALE"}}
	s := serve(t, w)
	doc, _ := s.saved(context.Background())
	secret := connector.NewSecret("synthetic-key-0000000000000000000000000000")
	recovery := connector.KeyRecovery{Revision: doc.Revision, Generation: doc.Connector.Generation}
	request := ConnectCommand{ComputerID: first().Text("computer.computerId"), TunnelID: "tunnel", Revision: doc.Revision, Key: &secret, Recovery: &recovery}
	got, _ := s.Connect(context.Background(), request)
	if got.Status != Refused || got.Step != KeySaved || got.Code != "CONNECTOR_RECOVERY_STALE" {
		t.Fatal(got)
	}
	expect(t, w, "reserve", "supersede", "changing", "key tunnel", "release", "answered")
	recovery.Revision++
	got, _ = s.Connect(context.Background(), request)
	if got.Status != Refused || got.Step != KeyAdmission {
		t.Fatal(got)
	}
}

func TestStopDuringDiscoveryAndStaleDiscoveryEndBeforeSaving(t *testing.T) {
	for _, stop := range []bool{true, false} {
		w := &world{document: saved("tunnel"), stop: capability.ConnectionAnswer{Status: Done}, stopped: Done}
		s := serve(t, w)
		s.deps.Build = helper{}
		s.deps.Discovery = helper{world: w, probe: func() {
			shown, _ := s.Watch(context.Background(), WatchQuery{})
			if shown.Step != discovery || shown.Outcome != 0 {
				t.Fatal(shown)
			}
			if stop {
				_, _ = s.Stop(context.Background(), StopCommand{By: Owner})
			} else {
				w.document = w.document.With("revision", 9.0)
			}
		}}
		s.deps.Clients = clientWriter(func(context.Context, connector.ClientSelection, uint64) connector.Recorded {
			if stop {
				t.Fatal("saved after Stop")
			}
			return connector.Recorded{Status: Refused, Code: changed}
		})
		got := askWindow(s, w, true)
		if got.Step != discovery || got.Status != Refused {
			t.Fatal(got)
		}
		if slices.Contains(w.noted(), "key tunnel") || slices.Contains(w.noted(), "start held") {
			t.Fatal(w.noted())
		}
	}
}

func TestAReplacementWaitsForItsOwnConfirmedStop(t *testing.T) {
	for _, halt := range []Status{Done, Refused, Unknown} {
		w := &world{document: withClient(runs("ready")), stop: capability.ConnectionAnswer{Status: halt}, stopped: Done, key: capability.KeyAnswer{Status: Unknown, Code: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN"}}
		s := serve(t, w)
		w.recording = func() {
			w.document = withClient(saved("tunnel")).With("revision", float64(w.document.Count("revision")+1))
		}
		got := askWindow(s, w, true)
		if halt != Done && (got.Step != stopping || got.Status != halt) {
			t.Fatal(got)
		}
		if halt == Done && (got.Step != KeySaved || got.Status != Unknown) {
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
		w := &world{document: withClient(runs("ready")), stop: capability.ConnectionAnswer{Status: Done}, stopped: Done}
		w.state = connector.Process{Running: true, Runtime: "run", Session: connector.Session{Open: true}}
		s := serve(t, w)
		fake := helper{world: w, judge: func() {
			if disconnect {
				_, _ = s.Stop(context.Background(), StopCommand{By: Owner})
			}
		}}
		s.deps.Health, s.deps.Counters = fake, fake
		got := askWindow(s, w, false)
		if disconnect {
			if got.Status != Refused || slices.Contains(w.noted(), "poll") {
				t.Fatal(got, w.noted())
			}
		} else {
			if got.Status != Done || got.Polling == nil || got.Polling.State != "recent" {
				t.Fatal(got, w.noted())
			}
			expect(t, w, "reserve", "supersede", "changing", "health", "poll", "release", "answered")
		}
	}
}
