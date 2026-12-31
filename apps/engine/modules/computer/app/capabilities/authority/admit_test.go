package authority

import (
	"context"
	"slices"
	"sync"
	"testing"

	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
)

// Admit answers what Change would first answer, and does nothing.
func TestAdmitOnlyLooks(t *testing.T) {
	const route = "host.configure-codex-tasks"
	for name, row := range map[string]struct {
		kind  string
		given func(*world)
		code  string
	}{
		"free":            {route, func(*world) {}, ""},
		"unknown command": {"host.unheard-of", func(*world) {}, codeInput},
		"closed":          {route, func(w *world) { w.closed = true }, codeTransition},
		"running":         {route, func(w *world) { w.running = true }, "CONNECTOR_STOP_REQUIRED"},
	} {
		s, w := open(t)
		row.given(w)
		got, err := s.Admit(context.Background(), AdmitQuery{Kind: admission.Command(row.kind)})
		if err != nil || got.Code != row.code || w.asked != nil || reservationOf(s).Changing() {
			t.Error(name, got, err, w.asked)
		}
	}
	s, w := open(t)
	var during, free *AdmitResult
	w.on["apply"] = func() {
		during, _ = s.Admit(context.Background(), AdmitQuery{Kind: route})
		free, _ = s.Admit(context.Background(), AdmitQuery{Kind: "general.update"})
	}
	if change(t, s, w, rename); during.Code != codeTransition || free.Code != "" {
		t.Error("beside a change: ", during, free)
	}
	s.deps.Records = nil
	if got, _ := s.Admit(context.Background(), AdmitQuery{Kind: route}); got.Code != codeUnavailable {
		t.Error("without settings: ", got)
	}
}

func TestAdmissionAnswers(t *testing.T) {
	for name, row := range map[string]struct {
		command string
		given   func(*world)
		status  Status
		code    string
		asked   []string
	}{
		"unknown command": {`{"kind":"computer.unheard-of"}`, func(*world) {}, Refused, codeInput, nil},
		"running":         {rename, func(w *world) { w.running = true }, Refused, "CONNECTOR_STOP_REQUIRED", nil},
		"starting":        {rename, func(w *world) { w.starting = true }, Refused, "CONNECTOR_STOP_REQUIRED", nil},
		"free": {`{"kind":"general.update"}`, func(w *world) { w.running = true },
			Done, "", []string{"apply"}},
		"unfinished stop": {rename, func(w *world) { w.pending = true }, Refused, codeStopUnfinished, []string{"status"}},
		"unread journal": {rename, func(w *world) { w.failures["status"] = true },
			Unknown, codeUnconfirmed, []string{"status"}},
		"a journal left unwritable over its stop": {rename, func(w *world) { w.pending, w.failures["status"] = true, true },
			Refused, codeStopUnfinished, []string{"status"}},
		"the same after an unconfirmed stop": {`{"kind":"computer.update-commands"}`,
			func(w *world) { w.unconfirmed, w.pending, w.failures["status"] = true, true, true },
			Refused, codeStopUnfinished, []string{"unconfirmed", "status"}},
		// Forgetting the chosen Codex takes a route away: what cannot be read
		// or finished does not hold it, and a running connector still does.
		"a Codex removed over an unread journal": {`{"kind":"host.remove-codex"}`,
			func(w *world) { w.failures["status"] = true }, Done, codeUnconfirmed, []string{"status", "apply"}},
		"a Codex removed over an unfinished stop": {`{"kind":"host.remove-codex"}`,
			func(w *world) { w.pending = true }, Done, codeUnconfirmed, []string{"status", "apply"}},
		"a Codex removed beside a connector": {`{"kind":"host.remove-codex"}`,
			func(w *world) { w.running = true }, Refused, "CONNECTOR_STOP_REQUIRED", nil},
		"another Codex over an unread journal": {`{"kind":"host.select-codex"}`,
			func(w *world) { w.failures["status"] = true }, Unknown, codeUnconfirmed, []string{"status"}},
		"the stop not asked": {rename, func(w *world) { w.failures["idle"] = true },
			Refused, codeTransition, []string{"status"}},
		"stop not begun": {rename, func(w *world) { w.failures["begin"] = true },
			Unknown, codeUnconfirmed, []string{"status", "begin"}},
		"stop not confirmed": {rename, func(w *world) { w.failures["confirm"] = true },
			Unknown, codeUnconfirmed, []string{"status", "begin", "confirm"}},
		"unknown change": {rename, func(w *world) { w.failures["apply"] = true },
			Unknown, codeWrite, []string{"status", "begin", "confirm", "apply"}},
		"unconfirmed stop of a folder change": {`{"kind":"computer.update-commands"}`,
			func(w *world) { w.unconfirmed = true }, Unknown, codeUnconfirmed, []string{"unconfirmed", "status"}},
		"unconfirmed stop that an original stop left": {`{"kind":"computer.update-commands"}`,
			func(w *world) { w.unconfirmed, w.pending = true, true }, Refused, codeStopUnfinished, []string{"unconfirmed", "status"}},
		"unread lifecycle": {`{"kind":"computer.update-commands"}`,
			func(w *world) { w.failures["unconfirmed"] = true }, Unknown, codeUnconfirmed, []string{"unconfirmed", "status"}},
		// Its owner asks Reserve; the command here only applies.
		"key change": {`{"kind":"connector.configure"}`, func(w *world) { w.running = true },
			Done, "", []string{"apply"}},
	} {
		s, w := open(t)
		row.given(w)
		got := change(t, s, w, row.command)
		if got.Status != row.status || got.Code != row.code || !slices.Equal(w.asked, row.asked) {
			t.Error(name, got.Status, got.Code, w.asked)
		}
		if free, _ := reservationOf(s).Take(capability.HolderStart, ""); free == nil || w.claimed {
			t.Error(name, "keeps the authority")
		}
	}
}

func TestTheConnectorIsAskedOfItsOwners(t *testing.T) {
	w := &world{}
	s := &Capability{deps: Dependencies{Starts: w, Slot: worldSlot{w, slotcap.New(&sync.Mutex{})}}}
	if s.facts().ConnectorRunning || !s.facts().Drainable {
		t.Fatal("an idle connector")
	}
	w.running = true
	if facts := s.facts(); !facts.ConnectorRunning || !facts.Drainable {
		t.Fatal(facts)
	}
	w.running, w.starting = false, true
	if facts := s.facts(); !facts.ConnectorRunning || facts.Drainable {
		t.Fatal(facts)
	}
	w.starting = false
	release, ok := s.deps.Slot.Claim()
	if facts := s.facts(); !ok || !facts.ConnectorRunning || facts.Drainable {
		t.Fatal("the slot was not claimed", facts)
	}
	release()
	if s.deps.Slot.Busy() {
		t.Fatal("the slot was not given back")
	}
}
