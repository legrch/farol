package host

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

type served struct {
	t       *testing.T
	owner   *app.Service
	methods map[string]desktop.Method
	calls   int
}

func serve(t *testing.T) *served {
	owner := app.New(app.Dependencies{})
	return &served{t: t, owner: owner, methods: Methods(owner)}
}

// call asks one method under a fresh operation ID.
func (s *served) call(method, body string) *desktop.Outcome {
	s.t.Helper()
	s.calls++
	return s.under("op-"+strconv.Itoa(s.calls), method, body)
}

func (s *served) under(operation, method, body string) *desktop.Outcome {
	s.t.Helper()
	outcome, err := s.methods[method].Handle(context.Background(), desktop.Request{OperationID: operation, Body: json.RawMessage(body)})
	if err != nil || outcome == nil {
		s.t.Fatal(method, outcome, err)
	}
	return outcome
}

func (s *served) ok(method, body, answer string) {
	s.t.Helper()
	if got := s.call(method, body); got.Status != "ok" || string(got.Data) != answer {
		s.t.Fatal(method, got.Status, got.Code, string(got.Data))
	}
}

const quiet = `"quit":false,"update":false,"agent":false,"configuring":false,"fresh":false`

func TestThePushAndTheEntriesOverTheWire(t *testing.T) {
	s := serve(t)
	s.ok("computer.desktop.enter", `{"kind":"chatgpt-task","operationId":"task"}`, `{"admission":"closed"}`)
	s.ok("computer.desktop.facts", `{"counter":"7",`+quiet+`,"fence":{"status":"recovered","code":"C","held":true},`+
		`"resources":{"executable":"/app/run","directory":"/app/code","pinned":false}}`, `{"applied":true}`)
	s.ok("computer.desktop.facts", `{"counter":"7",`+quiet+`}`, `{"applied":false}`)
	held, err := s.owner.Facts(context.Background(), app.FactsQuery{})
	if err != nil || held.Closed || held.Fence.Status != "recovered" || held.Fence.Code != "C" || !held.Fence.Held {
		t.Fatalf("%+v %v", held, err)
	}
	s.ok("computer.desktop.enter", `{"kind":"chatgpt-task","operationId":"task"}`, `{"admission":"entered"}`)
	s.ok("computer.desktop.enter", `{"kind":"chatgpt-task","operationId":"task"}`, `{"admission":"entered"}`)
	if got := s.call("computer.desktop.enter", `{"kind":"workspace-mutation","operationId":"task"}`); got.Status == "ok" {
		t.Fatal("two kinds under one operation")
	}
	s.ok("computer.desktop.leave", `{"operationId":"task"}`, `{}`)
	s.ok("computer.desktop.leave", `{"operationId":"task"}`, `{}`)
	release, ok := Desktop{Owner: s.owner}.Quiet()
	if !ok {
		t.Fatal("still entered")
	}
	defer release()
	s.ok("computer.desktop.enter", `{"kind":"codex-host-task","operationId":"next"}`, `{"admission":"busy"}`)
}

func TestAMalformedOrRepeatedRequestHasNoEffect(t *testing.T) {
	s := serve(t)
	for _, row := range [][2]string{
		{"computer.desktop.facts", `{"counter":"1"}`},
		{"computer.desktop.facts", `{"counter":"-1",` + quiet + `}`},
		{"computer.desktop.enter", `{"kind":"connector-task","operationId":"task"}`},
		{"computer.desktop.leave", `{}`},
		{"computer.desktop.leave", `{"operationId":"task","extra":true}`},
	} {
		if got := s.call(row[0], row[1]); got.Status == "ok" {
			t.Fatal("taken", row)
		}
	}
	if got := s.under("", "computer.desktop.leave", `{"operationId":"task"}`); got.Status == "ok" {
		t.Fatal("taken without an operation ID")
	}
	body := `{"counter":"1",` + quiet + `}`
	if got := s.under("same", "computer.desktop.facts", body); got.Status != "ok" {
		t.Fatal(got.Code)
	}
	again := s.under("same", "computer.desktop.facts", `{"counter":"2",`+quiet+`}`)
	if again.Status != "unknown" || again.Code != codeRepeated {
		t.Fatal(again.Status, again.Code)
	}
	s.ok("computer.desktop.facts", `{"counter":"2",`+quiet+`}`, `{"applied":true}`)
}

// Served in the order they were sent, none behind another.
func TestTheMethodsAreOrderedAndTheirBodiesClosed(t *testing.T) {
	for name, method := range Methods(app.New(app.Dependencies{})) {
		if method.Concurrent || !wire.RequiresOperationID(name) {
			t.Fatal(name)
		}
	}
}

// told is the image owner that notes what it was asked to recheck.
type told struct{ image capability.Image }

func (i *told) Recheck(_ context.Context, asked capability.Image) error {
	i.image = asked
	return nil
}

func TestThePushNamesTheDigestOfAPinnedCopy(t *testing.T) {
	seen := &told{}
	owner := app.New(app.Dependencies{Image: seen})
	s := &served{t: t, owner: owner, methods: Methods(owner)}
	digest := strings.Repeat("a", 64)
	push := func(counter, digest string) string {
		return `{"counter":"` + counter + `",` + quiet + `,"resources":{"executable":"/copy/run","directory":"/copy/code","pinned":true` + digest + `}}`
	}
	s.ok("computer.desktop.facts", push("1", `,"digest":"`+digest+`"`), `{"applied":true}`)
	if _, err := owner.Resources(context.Background(), app.ResourcesQuery{}); err != nil ||
		seen.image != (capability.Image{Directory: "/copy/code", Executable: "/copy/run", Digest: digest}) {
		t.Fatal(seen.image, err)
	}
	// One that is not told reaches the owner of the image as such, which refuses it.
	s.ok("computer.desktop.facts", push("2", ""), `{"applied":true}`)
	if _, err := owner.Resources(context.Background(), app.ResourcesQuery{}); err != nil || seen.image.Digest != "" {
		t.Fatal(seen.image, err)
	}
	if got := s.call("computer.desktop.facts", push("3", `,"digest":"short"`)); got.Status == "ok" {
		t.Fatal("no digest")
	}
}
