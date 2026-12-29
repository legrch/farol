// The Go owner of the connector key and the app verification replays what the
// desktop did, as recorded in tests/fixtures/connector-credential-cases.json.
// The fixture is frozen: the desktop code it was recorded from is removed.
// Every command must answer the same code, call the settings, the key file, the claims and the
// proof in the same order, leave the same bytes and keep the same recovery.
package custody_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	owner "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	files "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/custody"
	store "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	"github.com/legrch/farol/pkg/fake"
)

const (
	now     = "2026-10-04T09:00:00.000Z"
	attempt = "00000000-0000-4000-8000-0000000000aa"
)

type fault struct{ On, Kind string }

type write struct {
	C       string
	General json.RawMessage
}

type row struct {
	Op     string
	A      map[string]json.RawMessage
	Faults []fault
	During string
	W      []write
	R      string
	E      []string
	D, K   string
	C      map[string]string
	V      *held
}

type held struct {
	Generation, Revision uint64
	TunnelID             *string
}

type setup struct {
	Document, Key, Claim            string
	OpenClaims, Running, Unresolved bool
}

type scenario struct {
	Name  string
	Setup *setup
	Text  string
	Steps []row
}

var errSynthetic = errors.New("SYNTHETIC_FAILURE")

// desktop is one process over one folder.
type desktop struct {
	t              *testing.T
	root           string
	setup          setup
	owner          *owner.Service
	service        *service.Service
	step           row
	events         []string
	save, readback bool
	unreadable     bool
	// claiming and proving run while the claim is written and the proof read.
	claiming, proving func()
	// recording runs between the service's last look and the writer's turn.
	recording func()
	asking    func()
	timers    client.Timers
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (d *desktop) path(parts ...string) string {
	return filepath.Join(append([]string{d.root}, parts...)...)
}

// documents is the real store with the failures a row recorded.
type documents struct {
	*store.File
	d *desktop
}

func (s documents) Save(next *document.Object, fence repo.DocumentFence) (bool, error) {
	if s.d.save {
		s.d.save = false
		return false, errSynthetic
	}
	attempted, err := s.File.Save(next, fence)
	if s.d.readback && attempted && err == nil {
		s.d.readback, s.d.unreadable = false, true
	}
	return attempted, err
}

func (s documents) Load() (*document.Object, error) {
	if s.d.unreadable {
		s.d.unreadable = false
		return nil, errSynthetic
	}
	return s.File.Load()
}

// records notes each change of the connector record and arms its fault.
type records struct {
	owner.Credentials
	d *desktop
}

func (r records) note(event string) {
	r.d.events = append(r.d.events, event)
	for _, f := range r.d.step.Faults {
		if f.On == event {
			r.d.save, r.d.readback = f.Kind == "save", f.Kind == "readback"
		}
	}
}

func (r records) BeginCredential(ctx context.Context, binding *connector.KeyBinding) connector.Recorded {
	r.note("begin")
	return r.Credentials.BeginCredential(ctx, binding)
}
func (r records) CompleteCredential(ctx context.Context, tunnel string, generation, revision uint64) connector.Recorded {
	r.note("complete")
	return r.Credentials.CompleteCredential(ctx, tunnel, generation, revision)
}
func (r records) ReleaseCredential(ctx context.Context, generation, revision uint64) connector.Recorded {
	r.note("release")
	return r.Credentials.ReleaseCredential(ctx, generation, revision)
}
func (r records) SaveCredential(ctx context.Context, credential connector.Credential) connector.Recorded {
	r.note("credential")
	return r.Credentials.SaveCredential(ctx, credential)
}
func (r records) SaveTunnel(ctx context.Context, tunnel string) connector.Recorded {
	r.note("tunnel")
	return r.Credentials.SaveTunnel(ctx, tunnel)
}
func (r records) MarkPending(ctx context.Context, scope connector.AppScope, separate *connector.SeparateScope) connector.Recorded {
	r.note("pending")
	return r.Credentials.MarkPending(ctx, scope, separate)
}
func (r records) ClearPending(ctx context.Context, expected connector.PendingExpectation) connector.Recorded {
	r.note("clear")
	return r.Credentials.ClearPending(ctx, expected)
}
func (r records) Attach(ctx context.Context, proof connector.AttachmentProof, scope *connector.AppScope, at time.Time, admit func() bool) connector.Recorded {
	r.note("attach")
	if r.d.recording != nil {
		r.d.recording()
	}
	return r.Credentials.Attach(ctx, proof, scope, at, admit)
}

// keys is the real key file with what a row did beside its replacement.
type keys struct {
	*files.File
	d *desktop
}

func (k keys) Stored() (bool, error) {
	k.d.events = append(k.d.events, "key:status")
	return k.File.Stored()
}

func (k keys) Digest() (string, bool, error) {
	k.d.events = append(k.d.events, "key:digest")
	return k.File.Digest()
}

func (k keys) Store(value connector.Secret) error {
	k.d.events = append(k.d.events, "key:store")
	switch k.d.step.During {
	case "key-kept":
		return fmt.Errorf("%w: synthetic", repo.CredentialKept)
	case "key-unknown":
		must(k.d.t, k.File.Store(value))
		return errSynthetic
	case "another-change":
		k.d.write()
	case "file-moved":
		path := k.d.path("state", "config.json")
		raw, err := os.ReadFile(path)
		must(k.d.t, err)
		must(k.d.t, os.WriteFile(path, []byte(strings.Replace(string(raw), `"sidebarDefault": "full"`, `"sidebarDefault": "rail"`, 1)), 0o600))
	}
	return k.File.Store(value)
}

type claims struct {
	*files.Claims
	d *desktop
}

func (c claims) Claimed(challenge string) (bool, error) {
	c.d.events = append(c.d.events, "claim:exists")
	return c.Claims.Claimed(challenge)
}

func (c claims) Claim(challenge string, record []byte) error {
	err := c.Claims.Claim(challenge, record)
	if c.d.claiming != nil {
		c.d.claiming()
	}
	if err == nil {
		c.d.events = append(c.d.events, "claim:create")
	}
	return err
}

// ReserveKeyChange grants: what the authority refuses is recorded in the rows
// of tests/integration/authority.
func (d *desktop) ReserveKeyChange(context.Context) (func(), connector.Recorded) {
	return func() {}, connector.Recorded{Status: connector.RecordDone}
}

func (d *desktop) Running(context.Context) bool    { return d.setup.Running }
func (d *desktop) Unresolved(context.Context) bool { return d.setup.Unresolved }
func (d *desktop) Absent(context.Context) bool {
	if d.asking != nil {
		d.asking()
	}
	return !d.setup.Running && !d.setup.Unresolved
}

func (d *desktop) Proof(context.Context) (*capability.VerificationProof, error) {
	d.events = append(d.events, "proof")
	d.write()
	if d.proving != nil {
		d.proving()
	}
	var word string
	if json.Unmarshal(d.step.A["proof"], &word) == nil {
		if word == "none" {
			return nil, nil
		}
		return nil, errSynthetic
	}
	var proof struct {
		ChallengeSHA256, BuildID, ConnectorGeneration, ReceiptSHA256 string
		WorkspaceID                                                  *string
	}
	must(d.t, json.Unmarshal(d.step.A["proof"], &proof))
	return &capability.VerificationProof{ChallengeSHA256: proof.ChallengeSHA256, WorkspaceID: proof.WorkspaceID,
		BuildID: proof.BuildID, ConnectorGeneration: proof.ConnectorGeneration, ReceiptSHA256: proof.ReceiptSHA256}, nil
}

// write makes the other writer's changes of the row, past the recorded ports.
func (d *desktop) write() {
	for _, w := range d.step.W {
		command := owner.ChangeCommand{}
		if w.General != nil {
			value, err := document.Decode(w.General)
			must(d.t, err)
			general, _ := value.(*document.Object)
			command.Edit = settings.General(general)
		} else {
			command.Rule, command.SkipUnchanged = ruled(d.t, w.C), strings.Contains(w.C, `"kind":"commands"`)
		}
		result, err := d.owner.Change(context.Background(), command)
		must(d.t, err)
		if result.Status != owner.Done {
			d.t.Fatal("the other write was not made", result.Code)
		}
	}
}

// ruled is the change of one recorded command by the rule it names.
func ruled(t *testing.T, command string) settings.Change {
	t.Helper()
	value, err := document.Decode([]byte(command))
	read, _ := value.(*document.Object)
	if err != nil || read == nil {
		t.Fatal(command, err)
	}
	change, err := policy.Change(read.Text("kind"), read.Text("now"), read.At("input"))
	if err != nil {
		t.Fatal(command, err)
	}
	return change
}

var buildID = strings.Repeat("a", 64)

func (d *desktop) start() {
	file, err := store.Open(d.path("state"))
	must(d.t, err)
	key, err := files.Open(d.path("private"))
	must(d.t, err)
	claimed, err := files.OpenClaims(d.path("claims"))
	must(d.t, err)
	d.owner = owner.New(owner.Dependencies{Documents: documents{file, d}, NewID: func() string { return attempt }})
	_, err = d.owner.Initialize(context.Background(), owner.InitializeCommand{})
	must(d.t, err)
	at, err := time.Parse(time.RFC3339, now)
	must(d.t, err)
	d.service = service.New(service.Dependencies{
		Authority: d,
		Records:   records{owner.Credentials{Settings: d.owner}, d}, Keys: keys{key, d}, Claims: claims{claimed, d},
		Process: d, Proofs: d, BuildID: buildID,
		Now: func() time.Time { return at }, NewID: func() string { return attempt }, Timers: d.timers,
	})
}

type scope struct {
	TunnelID                                    string
	ConnectorGeneration, ComputerGeneration     uint64
	RuntimeGeneration, ChallengeSHA256, BuildID string
	WorkspaceID                                 *string
	AppName                                     string
}

func (d *desktop) arg(name string, into any) bool {
	raw, ok := d.step.A[name]
	if ok {
		must(d.t, json.Unmarshal(raw, into))
	}
	return ok
}

func (d *desktop) scope() *connector.AppScope {
	var in scope
	if !d.arg("scope", &in) {
		return nil
	}
	return &connector.AppScope{TunnelID: in.TunnelID, ConnectorGeneration: in.ConnectorGeneration,
		ComputerGeneration: in.ComputerGeneration, RuntimeGeneration: in.RuntimeGeneration,
		ChallengeSHA256: in.ChallengeSHA256, BuildID: in.BuildID, WorkspaceID: in.WorkspaceID, AppName: in.AppName}
}

func word(outcome service.Outcome) (string, service.Status) {
	if outcome.Status == service.Done {
		return "ok", outcome.Status
	}
	return outcome.Code, outcome.Status
}

// run makes the row's command and answers the desktop's word for it with the
// status, which is zero for a row that is no command.
func (d *desktop) run(ctx context.Context) (string, service.Status) {
	switch d.step.Op {
	case "restart":
		d.start()
		return "ok", 0
	case "write":
		d.write()
		return "ok", 0
	case "configure", "setup":
		command := service.ConfigureCommand{}
		d.arg("tunnelId", &command.TunnelID)
		var key *string
		if d.arg("key", &key) && key != nil {
			secret := connector.NewSecret(*key)
			command.Key = &secret
		}
		if d.step.Op == "setup" {
			command.Setup = &service.Setup{}
			var named *held
			if d.arg("recovery", &named) {
				command.Setup.Recovery = &service.Recovery{Generation: named.Generation, Revision: named.Revision, TunnelID: named.TunnelID}
			}
		}
		result, err := d.service.Configure(ctx, command)
		must(d.t, err)
		return word(result.Outcome)
	case "claim", "clear":
		d.write()
		asked := *d.scope()
		var separate bool
		d.arg("separate", &separate)
		if d.step.Op == "clear" {
			result, err := d.service.Clear(ctx, service.ClearCommand{Scope: asked, Separate: separate})
			must(d.t, err)
			return word(result.Outcome)
		}
		command := service.ClaimCommand{Scope: asked}
		if separate {
			command.Separate = &service.Separate{
				Scope: connector.SeparateScope{TunnelID: asked.TunnelID, AppName: asked.AppName,
					ConnectorGeneration: asked.ConnectorGeneration, ComputerGeneration: asked.ComputerGeneration,
					RuntimeGeneration: asked.RuntimeGeneration, ChallengeSHA256: asked.ChallengeSHA256,
					BuildID: asked.BuildID, WorkspaceID: asked.WorkspaceID},
				Binding: wire.Binding{BuildID: asked.BuildID, ProfileID: "profile", BackendGeneration: "backend",
					RuntimeID: "runtime", ConnectorGeneration: strconv.FormatUint(asked.ConnectorGeneration, 10)},
			}
		}
		result, err := d.service.Claim(ctx, command)
		must(d.t, err)
		return word(result.Outcome)
	case "attach":
		command := service.AttachCommand{Scope: d.scope()}
		var wanted *string
		if d.arg("wanted", &wanted) {
			command.Wanted = &connector.Wanted{WorkspaceID: wanted}
		}
		result, err := d.service.Attach(ctx, command)
		must(d.t, err)
		d.evidence(result)
		return word(result.Outcome)
	}
	d.t.Fatal("unknown row", d.step.Op)
	return "", 0
}

func (d *desktop) evidence(result *service.AttachResult) {
	raw, ok := d.step.A["evidence"]
	if ok != (result.Evidence != nil) {
		d.t.Fatalf("evidence: recorded %v, answered %+v", ok, result.Evidence)
	}
	if !ok {
		return
	}
	var want struct {
		RuntimeGeneration              string
		ComputerGeneration             uint64
		WorkspaceID                    *string
		ChallengeSHA256, ReceiptSHA256 string
	}
	must(d.t, json.Unmarshal(raw, &want))
	got := *result.Evidence
	if !reflect.DeepEqual(got, service.Evidence{RuntimeGeneration: want.RuntimeGeneration, ComputerGeneration: want.ComputerGeneration,
		WorkspaceID: want.WorkspaceID, ChallengeSHA256: want.ChallengeSHA256, ReceiptSHA256: want.ReceiptSHA256}) {
		d.t.Fatalf("evidence %+v, recorded %+v", got, want)
	}
}

func (d *desktop) digest(parts ...string) string {
	raw, err := os.ReadFile(d.path(parts...))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:16]
}

func (d *desktop) claims() map[string]string {
	// The open claim folder of one case is still readable by its owner.
	entries, err := os.ReadDir(d.path("claims"))
	must(d.t, err)
	found := map[string]string{}
	for _, entry := range entries {
		raw, err := os.ReadFile(d.path("claims", entry.Name()))
		must(d.t, err)
		found[entry.Name()] = string(raw)
	}
	return found
}

func open(t *testing.T, given setup, text string) *desktop {
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	d := &desktop{t: t, timers: &fake.Timers{}, root: root, setup: given}
	for _, name := range []string{"state", "private", "claims"} {
		must(t, os.Mkdir(d.path(name), 0o700))
	}
	must(t, os.WriteFile(d.path("state", "config.json"), []byte(text), 0o600))
	if given.Key != "" {
		must(t, os.WriteFile(d.path("private", "control-plane-api-key"), []byte(given.Key), 0o600))
	}
	if given.Claim != "" {
		must(t, os.WriteFile(d.path("claims", connector.ClaimName(given.Claim)), []byte("partial"), 0o600))
	}
	if given.OpenClaims {
		must(t, os.Chmod(d.path("claims"), 0o750))
	}
	d.start()
	return d
}

func TestConnectorCredentialRows(t *testing.T) {
	raw, err := os.ReadFile("../../fixtures/connector-credential-cases.json")
	must(t, err)
	var table struct{ Cases []scenario }
	must(t, json.Unmarshal(raw, &table))
	texts, replayed := map[string]string{}, 0
	for _, c := range table.Cases {
		if name, ok := strings.CutPrefix(c.Name, "document:"); ok {
			texts[name] = c.Text
			continue
		}
		replayed++
		t.Run(c.Name, func(t *testing.T) {
			d := open(t, *c.Setup, texts[c.Setup.Document])
			key, claimed := d.digest("private", "control-plane-api-key"), d.claims()
			for i, step := range c.Steps {
				d.step, d.events = step, []string{}
				d.save, d.readback, d.unreadable = false, false, false
				answer, status := d.run(context.Background())
				d.save, d.readback, d.unreadable = false, false, false
				at := fmt.Sprintf("step %d %s", i, step.Op)
				if answer != step.R {
					t.Fatalf("%s answered %s, the desktop %s", at, answer, step.R)
				}
				if !slices.Equal(d.events, step.E) {
					t.Fatalf("%s called %v, the desktop %v", at, d.events, step.E)
				}
				if got := d.digest("state", "config.json"); got != step.D {
					written, _ := os.ReadFile(d.path("state", "config.json"))
					t.Fatalf("%s left other settings:\n%s", at, written)
				}
				keyed, claims := d.digest("private", "control-plane-api-key"), d.claims()
				if keyed != step.K || !reflect.DeepEqual(claims, step.C) {
					t.Fatalf("%s left key %q and claims %v, the desktop %q and %v", at, keyed, claims, step.K, step.C)
				}
				// Refused says that nothing of this command reached the key or the
				// claims.
				if status == service.Refused && (keyed != key || !reflect.DeepEqual(claims, claimed)) {
					t.Fatalf("%s is refused although it wrote", at)
				}
				key, claimed = keyed, claims
				recovery, err := d.service.Recovery(context.Background(), service.RecoveryQuery{})
				must(t, err)
				var got *held
				if r := recovery.Recovery; r != nil {
					got = &held{Generation: r.Generation, Revision: r.Revision, TunnelID: r.TunnelID}
				}
				if !reflect.DeepEqual(got, step.V) {
					t.Fatalf("%s keeps %+v, the desktop %+v", at, got, step.V)
				}
			}
		})
	}
	if replayed < 40 {
		t.Fatal("rows are missing", replayed)
	}
}

// prepared is a desktop whose runtime waits for the answer to one challenge,
// with the scope a check of it is asked over.
func prepared(t *testing.T, spoil func(*document.Object) *document.Object) (*desktop, connector.AppScope) {
	t.Helper()
	raw, err := os.ReadFile("../../fixtures/connector-credential-cases.json")
	must(t, err)
	var table struct{ Cases []scenario }
	must(t, json.Unmarshal(raw, &table))
	at := slices.IndexFunc(table.Cases, func(c scenario) bool { return c.Name == "document:challenge" })
	value, err := document.Decode([]byte(table.Cases[at].Text))
	must(t, err)
	object, _ := value.(*document.Object)
	if spoil != nil {
		object = spoil(object)
	}
	d := open(t, setup{Running: true}, string(document.Indented(object)))
	workspace := "00000000-0000-4000-8000-000000000001"
	scope := connector.AppScope{TunnelID: "tunnel_ui_fixture", ConnectorGeneration: 1, ComputerGeneration: 1,
		RuntimeGeneration: strings.Repeat("b", 64), ChallengeSHA256: strings.Repeat("c", 64), BuildID: buildID,
		WorkspaceID: &workspace, AppName: "Fixture app"}
	proof, err := json.Marshal(map[string]any{"challengeSha256": scope.ChallengeSHA256, "workspaceId": workspace,
		"buildId": buildID, "connectorGeneration": "1", "receiptSha256": strings.Repeat("d", 64)})
	must(t, err)
	d.step = row{A: map[string]json.RawMessage{"proof": proof}}
	return d, scope
}

// edit is a change of the document by another writer.
func (d *desktop) edit(path string, value any) {
	result, err := d.owner.Change(context.Background(), owner.ChangeCommand{
		Edit: func(before *document.Object) (*document.Object, error) { return before.With(path, value), nil },
	})
	must(d.t, err)
	if result.Status != owner.Done {
		d.t.Fatal("the other write was not made", result.Code)
	}
}

func TestAnAnsweredChallengeIsNotClaimed(t *testing.T) {
	d, scope := prepared(t, nil)
	attached, err := d.service.Attach(context.Background(), service.AttachCommand{Scope: &scope})
	must(t, err)
	if attached.Status != service.Done {
		t.Fatal("the proof was not attached", attached.Code)
	}
	settled, claims := d.digest("state", "config.json"), d.claims()
	claimed, err := d.service.Claim(context.Background(), service.ClaimCommand{Scope: scope})
	must(t, err)
	if claimed.Status != service.Refused || claimed.Code != "CONNECTOR_APP_VERIFICATION_STATE_CHANGED" {
		t.Fatal("an answered challenge was claimed", claimed.Status, claimed.Code)
	}
	if d.digest("state", "config.json") != settled || len(d.claims()) != len(claims) || len(claims) != 0 {
		t.Fatal("the refusal wrote", d.claims())
	}
}

func TestAChallengeReplacedDuringTheClaimIsNotMarkedPending(t *testing.T) {
	d, scope := prepared(t, nil)
	var replaced string
	d.claiming = func() {
		d.edit("connectors.secureMcp.challenge.challengeSha256", strings.Repeat("e", 64))
		replaced = d.digest("state", "config.json")
	}
	claimed, err := d.service.Claim(context.Background(), service.ClaimCommand{Scope: scope})
	must(t, err)
	if claimed.Status != service.Unknown || claimed.Code != "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE" {
		t.Fatal("the replaced challenge was marked", claimed.Status, claimed.Code)
	}
	if replaced == "" || d.digest("state", "config.json") != replaced {
		t.Fatal("the pending record was written")
	}
	if _, kept := d.claims()[connector.ClaimName(scope.ChallengeSHA256)]; !kept {
		t.Fatal("the claim was not kept")
	}
}

func TestASelectionThatMovedDuringTheProofRecordsNothing(t *testing.T) {
	const other = "00000000-0000-4000-8000-000000000009"
	d, _ := prepared(t, func(object *document.Object) *document.Object {
		folders := object.List("computer.workspaces")
		first, _ := folders[0].(*document.Object)
		second := first.With("workspaceId", other).With("root", "/tmp/farol-other-fixture")
		return object.With("computer.workspaces", append(folders, second))
	})
	var moved string
	d.proving = func() {
		d.edit("setup.computer.verified.workspaceId", other)
		moved = d.digest("state", "config.json")
	}
	attached, err := d.service.Attach(context.Background(), service.AttachCommand{})
	must(t, err)
	if attached.Status != service.Refused || attached.Code != "CONNECTOR_APP_VERIFICATION_STATE_CHANGED" || attached.Evidence != nil {
		t.Fatal("the proof of an unselected folder was attached", attached.Status, attached.Code)
	}
	if moved == "" || d.digest("state", "config.json") != moved {
		t.Fatal("the attachment was written")
	}
}

// The writer asks for the whole scope in its own turn: what moved after the last
// look is recorded over by neither command.
func TestAScopeThatMovedBeforeTheWriteRecordsNothing(t *testing.T) {
	for name, record := range map[string]func(*desktop, connector.AppScope) (service.Outcome, *service.Evidence){
		"attach": func(d *desktop, scope connector.AppScope) (service.Outcome, *service.Evidence) {
			out, err := d.service.Attach(context.Background(), service.AttachCommand{Scope: &scope})
			must(d.t, err)
			return out.Outcome, out.Evidence
		},
		"confirm": func(d *desktop, scope connector.AppScope) (service.Outcome, *service.Evidence) {
			out, err := d.service.Confirm(context.Background(), service.ConfirmCommand{Scope: scope})
			must(d.t, err)
			return out.Outcome, out.Evidence
		},
	} {
		t.Run(name, func(t *testing.T) {
			d, scope := prepared(t, nil)
			var moved string
			d.recording = func() {
				d.edit("connectors.secureMcp.chatgptApp.name", "Another app")
				moved = d.digest("state", "config.json")
			}
			out, evidence := record(d, scope)
			if out.Status == service.Done || (out.Status == service.Unknown) != (name == "confirm") || evidence != nil {
				t.Fatal("recorded over other settings", out.Status, out.Code)
			}
			if moved == "" || d.digest("state", "config.json") != moved {
				t.Fatal("the attachment was written")
			}
		})
	}
}

// pauses tells each timer that is asked for.
type pauses struct {
	fake.Timers
	asked chan struct{}
}

func (p *pauses) Timer(after time.Duration) (<-chan time.Time, func() bool) {
	due, stop := p.Timers.Timer(after)
	p.asked <- struct{}{}
	return due, stop
}

// A check that waits for its proof holds neither owner's turn.
func TestTheSettingsAndTheChecksGoOnWhileAProofIsWaitedFor(t *testing.T) {
	d, scope := prepared(t, nil)
	timers := &pauses{asked: make(chan struct{}, 8)}
	d.timers = timers
	d.start()
	proof := d.step
	d.step = row{A: map[string]json.RawMessage{"proof": json.RawMessage(`"none"`)}}
	done := make(chan *service.ConfirmResult, 1)
	go func() {
		out, err := d.service.Confirm(context.Background(), service.ConfirmCommand{Scope: scope})
		if err != nil {
			t.Error(err)
		}
		done <- out
	}()
	// The bound of the wait, and the pause after its first look.
	<-timers.asked
	<-timers.asked
	d.edit("general.sidebarDefault", "rail")
	begun, err := d.service.Begin(context.Background(), service.BeginQuery{Scope: &scope})
	must(t, err)
	cleared, err := d.service.Clear(context.Background(), service.ClearCommand{Scope: scope, Separate: true})
	must(t, err)
	if begun.Status != service.Done || cleared.Status != service.Done {
		t.Fatal(begun.Code, cleared.Code)
	}
	d.step = proof
	if !timers.Fire(1, time.Time{}) {
		t.Fatal("the wait does not rest")
	}
	if out := <-done; out.Status != service.Done || out.Evidence == nil {
		t.Fatal(out.Status, out.Code)
	}
}

// A key change that ended with its process leaves the fence in the real
// settings and either key in the real file. The next process takes it over with
// the key the owner enters, and it is settled for the one after.
func TestTheNextProcessSettlesALostKeyChange(t *testing.T) {
	const lost, entered = "fixture-runtime-key-lost-0000000", "fixture-runtime-key-entered-0000"
	for name, during := range map[string]string{"the key was replaced": "key-unknown", "the settlement was not saved": ""} {
		t.Run(name, func(t *testing.T) {
			d, _ := prepared(t, nil)
			d.setup.Running, d.step = false, row{During: during, Faults: []fault{{On: "complete", Kind: "save"}}}
			change := func(key string, setup *service.Setup) service.Outcome {
				secret := connector.NewSecret(key)
				out, err := d.service.Configure(context.Background(), service.ConfigureCommand{TunnelID: "tunnel_entered", Key: &secret, Setup: setup})
				must(t, err)
				return out.Outcome
			}
			if out := change(lost, nil); out.Status != service.Unknown {
				t.Fatal("the change was not cut off", out.Code)
			}
			d.step, d.save = row{}, false
			d.start()
			fence := owner.Credentials{Settings: d.owner}.Current(context.Background())
			named := &service.Setup{Recovery: &service.Recovery{Generation: fence.Count("connectors.secureMcp.generation"), Revision: fence.Count("revision")}}
			if out := change(entered, nil); out.Status != service.Refused {
				t.Fatal("a key that names no fence was taken", out.Code)
			}
			if out := change(entered, named); out.Status != service.Done {
				t.Fatal("the fence was not settled", out.Code)
			}
			if out := change(lost, named); out.Status != service.Refused || out.Code != "CONNECTOR_RECOVERY_STALE" {
				t.Fatal("a second key over the same fence", out.Code)
			}
			d.start()
			settled := owner.Credentials{Settings: d.owner}.Current(context.Background())
			if settled.Flag("setup.connect.outcomeUnknown") || settled.Text("connectors.secureMcp.tunnelId") != "tunnel_entered" {
				t.Fatal("the fence came back")
			}
			held, err := os.ReadFile(d.path("private", "control-plane-api-key"))
			must(t, err)
			beside, err := os.ReadDir(d.path("private"))
			must(t, err)
			written, err := os.ReadFile(d.path("state", "config.json"))
			must(t, err)
			if string(held) != entered || len(beside) != 1 || strings.Contains(string(written), "fixture-runtime-key") {
				t.Fatal("the key file does not hold the entered key alone")
			}
		})
	}
}

func TestConnectBindsTheFenceAfterTheClientCheck(t *testing.T) {
	d, _ := prepared(t, nil)
	d.setup.Running = false
	current := owner.Credentials{Settings: d.owner}.Current(t.Context())
	entered := make(chan struct{})
	resume := make(chan struct{})
	d.asking = func() { close(entered); <-resume }
	key := connector.NewSecret("fixture-runtime-key-entered-0000")
	change := capability.KeyChange{TunnelID: "tunnel_entered", Key: &key, Binding: connector.KeyBinding{
		Revision: current.Count("revision"), ComputerID: current.Text("computer.computerId")}}
	result := make(chan capability.KeyAnswer, 1)
	go func() { result <- service.Connection{Custody: d.service}.Configure(t.Context(), change) }()
	select {
	case <-entered:
	case early := <-result:
		t.Fatal(early)
	}
	edited, err := d.owner.Record(t.Context(), owner.RecordCommand{Asked: owner.Asked{Kind: "general", Now: "2026-12-25T00:00:00.000Z",
		Input: []byte(`{"openAtLaunch":"activity","sidebarDefault":"rail","activityDetail":"technical"}`)}})
	close(resume)
	got := <-result
	must(t, err)
	if edited.Status != owner.Done || edited.Document.Count("revision") == current.Count("revision") {
		t.Fatal("the record did not move", edited.Status, edited.Code)
	}
	if got.Status != service.Refused || slices.Contains(d.events, "key:store") || !slices.Contains(d.events, "begin") {
		t.Fatal(got, d.events)
	}
}
