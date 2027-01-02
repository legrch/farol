package custody

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	custodycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/custody"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

// An invented value in the shape of a key: no account accepts it.
const marker = "fixture-runtime-key-marker-0000000000"

type keyFile struct {
	saved []connector.Secret
	// stored runs as a key is saved.
	stored func()
}

func (k *keyFile) HasCredential() (bool, error) { return len(k.saved) > 0, nil }
func (k *keyFile) DigestCredential() (*string, error) {
	if len(k.saved) == 0 {
		return nil, nil
	}
	value := k.saved[len(k.saved)-1].Digest()
	return &value, nil
}
func (k *keyFile) SaveCredential(value connector.Secret) error {
	k.saved = append(k.saved, value)
	if k.stored != nil {
		k.stored()
	}
	return nil
}
func (k *keyFile) SweepCredentials() error { return nil }
func (k *keyFile) ReferenceCredential() (string, error) {
	return "file:/private/control-plane-api-key", nil
}

// process is the connector process as the tunnel tells it.
type process struct {
	told *tunnel.State
}

func (p process) State() connector.Process {
	return connector.Process{
		Running:    p.told.Running,
		Unresolved: p.told.Unresolved,
	}
}

type routed struct {
	t       *testing.T
	server  *Server
	methods map[string]envelope.Method
	keys    *keyFile
	owned   *reservation
	tunnel  *tunnel.State
	// reads counts the answers: each reads the settings state once.
	reads *int
	// lost is what a read of the settings state fails with.
	lost *error
}

// reservation is this process's owner of the authority, held by another where
// taken.
type reservation struct {
	taken bool
	asked int
}

func (r *reservation) ReserveKeyChange(context.Context) *capabilityport.ReserveKeyChangeResult {
	r.asked++
	if r.taken {
		return &capabilityport.ReserveKeyChangeResult{
			Recorded: connector.Recorded{
				Status: connector.RecordRefused,
				Code:   "AUTHORITY_CHANGE_IN_PROGRESS",
			},
		}
	}
	r.taken = true
	return &capabilityport.ReserveKeyChangeResult{
		Release: func() { r.taken = false },
	}
}

func route(t *testing.T) routed {
	t.Helper()
	out, _ := records(t)
	return over(t, out)
}

// over are the methods over records, opened as boot does.
func over(t *testing.T, records *settingscap.Capability) routed {
	t.Helper()
	keys, ids, owned, reads, lost := &keyFile{}, fence.New(), &reservation{}, new(int), new(error)
	told := new(tunnel.State)
	custodyHold := custodycap.New(custodycap.Deps{
		Authority: owned,
		Records:   records,
		Display:   unseen{},
		Keys:      keys,
		Process:   process{told},
		Tunnel:    clientExit(func(context.Context) error { return nil }),
	})
	server := connect.NewServer()
	typed := New(custodyHold, func(context.Context) (*computerv1.SettingsState, error) {
		*reads++
		return &computerv1.SettingsState{
			Sequence: "1",
			Served:   "none",
		}, *lost
	})
	typed.Register(server)
	opened, err := rpc.Bind(server, invocation.Name, computerv1connect.CustodyServiceConfigureProcedure,
		computerv1connect.CustodyServiceSettleProcedure)
	if err != nil {
		t.Fatal(err)
	}
	methods := Methods(opened, ids.Claim)
	return routed{
		t:       t,
		server:  typed,
		methods: methods,
		keys:    keys,
		owned:   owned,
		tunnel:  told,
		reads:   reads,
		lost:    lost,
	}
}

func (r routed) call(method, operation string, body any) (*envelope.Outcome, wire.ComputerCustodyAnswer) {
	r.t.Helper()
	raw, ok := body.([]byte)
	if !ok {
		encoded, err := json.Marshal(body)
		if err != nil {
			r.t.Fatal(err)
		}
		raw = encoded
	}
	outcome, err := r.methods[method].Handle(context.Background(), envelope.Request{
		RequestID:   "request",
		OperationID: operation,
		Body:        raw,
	})
	if err != nil || outcome == nil {
		r.t.Fatal(method, err)
	}
	if said, _ := json.Marshal(outcome); strings.Contains(string(said), marker) || strings.Contains(string(said), "control-plane-api-key") {
		r.t.Fatal(method, "an answer carries the key or names its file")
	}
	var answer wire.ComputerCustodyAnswer
	if outcome.Status == "ok" {
		if err := json.Unmarshal(outcome.Data, &answer); err != nil {
			r.t.Fatal(err)
		}
	}
	return outcome, answer
}

func change(key *string) wire.ComputerCustodyConfigure {
	return wire.ComputerCustodyConfigure{
		TunnelId: "tunnel_fixture0000000000000000000000000",
		Key:      key,
	}
}

func said(code *string) string {
	if code == nil {
		return ""
	}
	return *code
}

// memory is the settings file in memory. moved replaces what the next reads
// see, as another writer of the file would.
type memory struct {
	saved   *document.Object
	moved   *document.Object
	refuses bool
}

func (m *memory) LoadDocument() (*document.Object, error) {
	if m.moved != nil {
		return m.moved, nil
	}
	return m.saved, nil
}

func (m *memory) SaveDocument(p repoport.SaveDocumentParams) (bool, error) {
	if m.refuses {
		return false, errors.New("disk full")
	}
	for _, check := range []func() error{p.Fence.BeforeWrite, p.Fence.BeforePublication} {
		if check != nil {
			if err := check(); err != nil {
				return false, err
			}
		}
	}
	m.saved = p.Document
	return true, nil
}

func (m *memory) ReplaceDocument(repoport.ReplaceDocumentParams) repoport.DocumentWrite {
	return repoport.DocumentWrite{Written: document.NotWritten}
}

func (m *memory) FenceDocument()   {}
func (m *memory) CheckRoom() error { return nil }

// HasApproval says no approval was ever held: a first run.
func (m *memory) HasApproval(context.Context) (bool, error) { return false, nil }

func records(t *testing.T) (*settingscap.Capability, *memory) {
	t.Helper()
	file := &memory{}
	owner := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		Documents: file,
		History:   file,
		IDs:       freshIDs(func() string { return "00000000-0000-4000-8000-000000000001" }),
	}))
	out := owner
	if out.Current(context.Background()) != nil {
		t.Fatal("nothing is shown before the owner read the file")
	}
	owner.Initialize(context.Background(), false)
	return out, file
}

func TestAnInvalidBodyIsRefusedWithoutItsText(t *testing.T) {
	r := route(t)
	for operation, body := range map[string][]byte{
		"an-unknown-member": []byte(`{"tunnelId":"t","key":"` + marker + `","more":1}`),
		"no-tunnel":         []byte(`{"key":"` + marker + `"}`),
		"a-claimed-fact":    []byte(`{"tunnelId":"t","key":"` + marker + `","reserved":true}`),
		"no-json":           []byte(`{"key":"` + marker),
	} {
		outcome, _ := r.call("computer.custody.configure", operation, body)
		if outcome.Status != "refused" || outcome.Code != "invalid_ingress_request" || !untouched(r) {
			t.Fatal(operation, outcome.Status, outcome.Code)
		}
		// The body alone was at fault: the same ID serves an admitted one.
		admitted := route(t)
		admitted.call("computer.custody.configure", operation, body)
		if outcome, _ := admitted.call("computer.custody.configure", operation, bodies()["computer.custody.configure"]); outcome.Status != "ok" || len(admitted.keys.saved) != 1 {
			t.Fatal(operation, "is no operation ID", outcome.Status, outcome.Code)
		}
	}
	for _, method := range effects {
		if outcome, _ := r.call(method, "", bodies()[method]); outcome.Status != "refused" || outcome.Code != "invalid_ingress_request" || !untouched(r) {
			t.Fatal(method, "an effect without an operation ID", outcome.Status, outcome.Code)
		}
	}
}

var effects = []string{"computer.custody.configure", "computer.custody.settle"}

// bodies is one admitted body of every method.
func bodies() map[string]any {
	key := marker
	return map[string]any{
		"computer.custody.configure": change(&key),
		"computer.custody.settle":    struct{}{},
	}
}

func untouched(r routed) bool {
	return *r.reads == 0 && r.owned.asked == 0 && len(r.keys.saved) == 0
}

func TestEveryMethodIsServedBesideTheOthers(t *testing.T) {
	r := route(t)
	if len(r.methods) != len(bodies()) {
		t.Fatal(r.methods)
	}
	for name := range bodies() {
		if method := r.methods[name]; !method.Concurrent || wire.RequiresOperationID(name) != slices.Contains(effects, name) {
			t.Error(name)
		}
	}
}

func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	r := route(t)
	gone, leave := context.WithCancel(t.Context())
	leave()
	for name, body := range bodies() {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request := envelope.Request{
			RequestID: "request",
			Body:      raw,
		}
		if slices.Contains(effects, name) {
			request.OperationID = "left-" + name
		}
		outcome, err := r.methods[name].Handle(gone, request)
		if outcome != nil || !errors.Is(err, context.Canceled) || !untouched(r) {
			t.Fatal(name, outcome, err)
		}
		if request.OperationID == "" {
			continue
		}
		// Its operation ID is spent all the same.
		if outcome, _ := r.call(name, request.OperationID, body); outcome.Status != "unknown" || outcome.Code != codeRepeated || !untouched(r) {
			t.Fatal(name, outcome.Status, outcome.Code)
		}
	}
}

func TestARepeatedOperationIsUnknownAndAsksNoOwner(t *testing.T) {
	for _, name := range effects {
		r := route(t)
		r.call(name, "operation", bodies()[name])
		reads, asked, saved := *r.reads, r.owned.asked, len(r.keys.saved)
		outcome, _ := r.call(name, "operation", bodies()[name])
		if outcome.Status != "unknown" || outcome.Code != codeRepeated || outcome.Data != nil || reads != 1 ||
			*r.reads != reads || r.owned.asked != asked || len(r.keys.saved) != saved {
			t.Fatal(name, outcome.Status, outcome.Code)
		}
	}
}

func TestAMalformedBodyLeavesItsOperationUnspent(t *testing.T) {
	r := route(t)
	for _, name := range effects {
		outcome, _ := r.call(name, "operation-"+name, []byte(`{"more":1}`))
		if outcome.Status != "refused" || outcome.Code != "invalid_ingress_request" || !untouched(r) {
			t.Fatal(name, outcome.Status, outcome.Code)
		}
	}
	for _, name := range effects {
		if outcome, _ := r.call(name, "operation-"+name, bodies()[name]); outcome.Status != "ok" {
			t.Fatal(name, outcome.Status, outcome.Code)
		}
	}
}

// An effect whose answer cannot be read took place all the same: its call fails
// and is never a refusal, and its operation is not run again.
func TestAnEffectWithoutItsAnswerIsNoRefusal(t *testing.T) {
	for _, name := range effects {
		r := route(t)
		*r.lost = errors.New("the settings cannot be read")
		raw, err := json.Marshal(bodies()[name])
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := r.methods[name].Handle(t.Context(), envelope.Request{
			RequestID:   "request",
			OperationID: "operation",
			Body:        raw,
		})
		if outcome != nil || !errors.Is(err, *r.lost) {
			t.Fatal(name, outcome, err)
		}
		saved := len(r.keys.saved)
		if name == "computer.custody.configure" && saved != 1 {
			t.Fatal("the key was not saved", saved)
		}
		*r.lost = nil
		if outcome, _ := r.call(name, "operation", bodies()[name]); outcome.Status != "unknown" || outcome.Code != codeRepeated || len(r.keys.saved) != saved {
			t.Fatal(name, outcome.Status, outcome.Code)
		}
	}
}

// unseen is a display that nobody looks at.
type unseen struct{}

func (unseen) ShowRecovery(*connector.KeyRecovery) {}
