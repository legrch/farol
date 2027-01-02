package settings

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

const (
	changing    = "computer.settings.document.change"
	publishing  = "computer.settings.document.publish"
	observation = "computer.settings.document.next"
)

// recorder answers as the owner would and remembers what it was asked.
type recorder struct {
	asked   []any
	until   time.Time
	outcome settingscap.Outcome
	next    settingscap.Awaited
	shown   settingscap.Shown
	// begun, where set, runs while the owner has an effect.
	begun func()
}

func (r *recorder) note(ask any) {
	r.asked = append(r.asked, ask)
	if r.begun != nil {
		r.begun()
	}
}

// awaited is what the last Next asked for.
type awaited struct {
	after   uint64
	settled bool
}

func (r *recorder) Ask(_ context.Context, asked request.Asked) settingscap.Outcome {
	r.note(asked)
	return r.outcome
}

func (r *recorder) Publish(_ context.Context, left settingscap.Left) *settingscap.Published {
	r.note(left)
	return &settingscap.Published{Outcome: r.outcome}
}

func (r *recorder) Next(ctx context.Context, after uint64, settled bool) *settingscap.Awaited {
	r.until, _ = ctx.Deadline()
	r.note(awaited{after, settled})
	return &r.next
}

func (r *recorder) Snapshot(context.Context) *settingscap.Shown { return &r.shown }

// served are the methods over owner, opened as boot does.
func served(t *testing.T, owner Owner) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(owner).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, computerv1connect.SettingsServiceChangeProcedure,
		computerv1connect.SettingsServicePublishProcedure, computerv1connect.SettingsServiceNextProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened, invocation.Claims())
}

func call(t *testing.T, methods map[string]envelope.Method, method, operation, body string) *envelope.Outcome {
	t.Helper()
	got, err := methods[method].Handle(t.Context(), envelope.Request{
		RequestID:   "request",
		OperationID: operation,
		Body:        []byte(body),
	})
	if err != nil || got == nil {
		t.Fatal(method, got, err)
	}
	return got
}

// answers holds the JSON of an answer to want, whatever the order of its members.
func answers(t *testing.T, got *envelope.Outcome, want string) {
	t.Helper()
	var said, expected any
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if got.Status != "ok" || json.Unmarshal(got.Data, &said) != nil || !reflect.DeepEqual(said, expected) {
		t.Fatalf("%s %s %s\nwant %s", got.Status, got.Code, got.Data, want)
	}
}

func soon() string { return envelope.Decimal(uint64(time.Now().Add(5 * time.Second).UnixMilli())) }

// bodies is one admitted body of every method.
func bodies() map[string]string {
	return map[string]string{
		changing:    `{"kind":"rename","now":"","input":"{\"name\":\"A\"}"}`,
		publishing:  `{}`,
		observation: `{"after":"0","deadlineMillis":"` + soon() + `"}`,
	}
}

// granted is what a published approval of one folder serves.
func granted() settings.Served {
	return settings.Served{
		Kind: settings.ServedGranted,
		Publication: &identity.Publication{
			Fence:              "4",
			StoreRevision:      "6",
			SettingsRevision:   "5",
			Generation:         "2",
			ApprovalDigest:     strings.Repeat("a", 64),
			PublishOperationID: "publication",
		},
	}
}

const publication = `"publication":{"fence":"4","storeRevision":"6","settingsRevision":"5","generation":"2","approvalDigest":"` +
	"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + `","publishOperationId":"publication"}`

var none = settings.Served{Kind: settings.ServedNone}

// small is a document whose bytes a test can spell, and encoded those in base64.
func small() *document.Object {
	return document.New(document.Pair{
		Key:   "a",
		Value: "<é>",
	})
}

const encoded = "eyJhIjoiPMOpPiJ9"

// Every method runs beside the others, and the next state alone waits in a lane.
func TestOnlyTheNextStateHasALane(t *testing.T) {
	methods := served(t, &recorder{})
	if len(methods) != 3 {
		t.Fatal(methods)
	}
	for name, method := range methods {
		want := envelope.Lane{}
		if name == observation {
			want = envelope.Lane{
				Name: "settings",
				Body: "SettingsDocumentNext",
			}
		}
		if method.Lane != want || !method.Concurrent {
			t.Error(name, method.Lane, method.Concurrent)
		}
	}
}

func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	gone, leave := context.WithCancel(t.Context())
	leave()
	for name, body := range bodies() {
		envelopeRequest := envelope.Request{
			RequestID: "request",
			Body:      []byte(body),
		}
		if name != observation {
			envelopeRequest.OperationID = "left-" + name
		}
		if out, err := methods[name].Handle(gone, envelopeRequest); out != nil || !errors.Is(err, context.Canceled) || len(owner.asked) != 0 {
			t.Fatal(name, out, err, owner.asked)
		}
		if envelopeRequest.OperationID == "" {
			continue
		}
		// Its operation ID is spent all the same.
		if out := call(t, methods, name, envelopeRequest.OperationID, body); out.Code != codeRepeated || len(owner.asked) != 0 {
			t.Fatal(name, out)
		}
	}
}

// An effect needs its operation identity, and a read takes none.
func TestAnInvalidRequestReachesNoOwner(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	for name, body := range bodies() {
		operation := map[bool]string{true: "read"}[name == observation]
		for _, ask := range [][2]string{{operation, body}, {map[bool]string{false: "op-" + name}[name == observation], `{"more":1}`}} {
			if out := call(t, methods, name, ask[0], ask[1]); out.Status != "refused" || out.Code != "invalid_ingress_request" || len(owner.asked) != 0 {
				t.Error(name, ask, out)
			}
		}
	}
}
