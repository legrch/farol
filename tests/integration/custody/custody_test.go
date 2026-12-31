// The Go owner of the connector key replays what the
// desktop did, as recorded in tests/fixtures/connector-credential-cases.json.
// The fixture is frozen: the desktop code it was recorded from is removed.
// Every command must answer the same code, call the settings and the key file in the same
// order, leave the same bytes and keep the same recovery.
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
	"strings"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/custody"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	owner "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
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
	V      *held
}

type held struct {
	Generation, Revision uint64
	TunnelID             *string
}

type setup struct {
	Document, Key       string
	Running, Unresolved bool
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
	service        *service.Capability
	step           row
	events         []string
	save, readback bool
	unreadable     bool
	asking         func()
	timers         client.Timers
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

// ReserveKeyChange grants: what the authority refuses is recorded in the rows
// of tests/integration/authority.
func (d *desktop) ReserveKeyChange(context.Context) (func(), connector.Recorded) {
	return func() {}, connector.Recorded{Status: connector.RecordDone}
}

func (d *desktop) State() connector.Process {
	return connector.Process{Running: d.setup.Running, Unresolved: d.setup.Unresolved}
}

// left is the proof that no client of an earlier core runs.
func (d *desktop) left(context.Context) error {
	if d.asking != nil {
		d.asking()
	}
	return nil
}

// write makes the other writer's changes of the row, past the recorded ports.
func (d *desktop) write() {
	for _, w := range d.step.W {
		var writer request.Change
		if w.General != nil {
			value, err := document.Decode(w.General)
			must(d.t, err)
			general, _ := value.(*document.Object)
			writer.Edit = settings.General(general)
		} else {
			writer.Rule, writer.SkipUnchanged = ruled(d.t, w.C), strings.Contains(w.C, `"kind":"commands"`)
		}
		result, err := d.owner.Change(context.Background(), owner.ChangeCommand(writer))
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
	d.owner = owner.New(owner.Dependencies{Documents: documents{file, d}, NewID: func() string { return attempt }})
	_, err = d.owner.Initialize(context.Background(), owner.InitializeCommand{})
	must(d.t, err)
	d.service = service.New(service.Dependencies{
		Authority: d,
		Records:   records{owner.Credentials{Settings: d.owner}, d}, Keys: keys{key, d},
		Process: d, Left: d.left,
	})
}

func (d *desktop) arg(name string, into any) bool {
	raw, ok := d.step.A[name]
	if ok {
		must(d.t, json.Unmarshal(raw, into))
	}
	return ok
}

func word(outcome capability.KeyAnswer) (string, connector.RecordStatus) {
	if outcome.Status == connector.RecordDone {
		return "ok", outcome.Status
	}
	return outcome.Code, outcome.Status
}

// run makes the row's command and answers the desktop's word for it with the
// status, which is zero for a row that is no command, and with what the answer
// says can still be settled.
func (d *desktop) run(ctx context.Context) (string, connector.RecordStatus, *connector.KeyRecovery) {
	switch d.step.Op {
	case "restart":
		d.start()
		return "ok", 0, nil
	case "write":
		d.write()
		return "ok", 0, nil
	case "configure", "setup":
		command := capability.KeyRequest{}
		d.arg("tunnelId", &command.TunnelID)
		var key *string
		if d.arg("key", &key) && key != nil {
			secret := connector.NewSecret(*key)
			command.Key = &secret
		}
		if d.step.Op == "setup" {
			command.Named = true
			var named *held
			if d.arg("recovery", &named) {
				command.Recovery = &connector.KeyRecovery{Generation: named.Generation, Revision: named.Revision, TunnelID: named.TunnelID}
			}
		}
		result := d.service.Change(ctx, command)
		answer, status := word(result)
		return answer, status, result.Recovery
	}
	d.t.Fatal("unknown row", d.step.Op)
	return "", 0, nil
}

func (d *desktop) digest(parts ...string) string {
	raw, err := os.ReadFile(d.path(parts...))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:16]
}

func open(t *testing.T, given setup, text string) *desktop {
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	d := &desktop{t: t, timers: &fake.Timers{}, root: root, setup: given}
	for _, name := range []string{"state", "private"} {
		must(t, os.Mkdir(d.path(name), 0o700))
	}
	must(t, os.WriteFile(d.path("state", "config.json"), []byte(text), 0o600))
	if given.Key != "" {
		must(t, os.WriteFile(d.path("private", "control-plane-api-key"), []byte(given.Key), 0o600))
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
			key := d.digest("private", "control-plane-api-key")
			for i, step := range c.Steps {
				d.step, d.events = step, []string{}
				d.save, d.readback, d.unreadable = false, false, false
				answer, status, recovery := d.run(context.Background())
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
				keyed := d.digest("private", "control-plane-api-key")
				if keyed != step.K {
					t.Fatalf("%s left key %q, the desktop %q", at, keyed, step.K)
				}
				// Refused says that nothing of this command reached the key.
				if status == connector.RecordRefused && keyed != key {
					t.Fatalf("%s is refused although it wrote", at)
				}
				key = keyed
				var got *held
				if r := recovery; r != nil {
					got = &held{Generation: r.Generation, Revision: r.Revision, TunnelID: r.TunnelID}
				}
				if !reflect.DeepEqual(got, step.V) {
					t.Fatalf("%s keeps %+v, the desktop %+v", at, got, step.V)
				}
			}
		})
	}
	if replayed < 24 {
		t.Fatal("rows are missing", replayed)
	}
}

// prepared is a desktop over the recorded document of a ready runtime.
func prepared(t *testing.T) *desktop {
	t.Helper()
	raw, err := os.ReadFile("../../fixtures/connector-credential-cases.json")
	must(t, err)
	var table struct{ Cases []scenario }
	must(t, json.Unmarshal(raw, &table))
	at := slices.IndexFunc(table.Cases, func(c scenario) bool { return c.Name == "document:ready" })
	return open(t, setup{Running: true}, table.Cases[at].Text)
}

// A key change that ended with its process leaves the fence in the real
// settings and either key in the real file. The next process takes it over with
// the key the owner enters, and it is settled for the one after.
func TestTheNextProcessSettlesALostKeyChange(t *testing.T) {
	const lost, entered = "fixture-runtime-key-lost-0000000", "fixture-runtime-key-entered-0000"
	for name, during := range map[string]string{"the key was replaced": "key-unknown", "the settlement was not saved": ""} {
		t.Run(name, func(t *testing.T) {
			d := prepared(t)
			d.setup.Running, d.step = false, row{During: during, Faults: []fault{{On: "complete", Kind: "save"}}}
			change := func(key string, named *connector.KeyRecovery) capability.KeyAnswer {
				secret := connector.NewSecret(key)
				return d.service.Change(context.Background(), capability.KeyRequest{TunnelID: "tunnel_entered", Key: &secret, Named: named != nil, Recovery: named})
			}
			if out := change(lost, nil); out.Status != connector.RecordUnknown {
				t.Fatal("the change was not cut off", out.Code)
			}
			d.step, d.save = row{}, false
			d.start()
			fence := owner.Credentials{Settings: d.owner}.Current(context.Background())
			named := &connector.KeyRecovery{Generation: fence.Count("connectors.secureMcp.generation"), Revision: fence.Count("revision")}
			if out := change(entered, nil); out.Status != connector.RecordRefused {
				t.Fatal("a key that names no fence was taken", out.Code)
			}
			if out := change(entered, named); out.Status != connector.RecordDone {
				t.Fatal("the fence was not settled", out.Code)
			}
			if out := change(lost, named); out.Status != connector.RecordRefused || out.Code != "CONNECTOR_RECOVERY_STALE" {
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
	d := prepared(t)
	d.setup.Running = false
	current := owner.Credentials{Settings: d.owner}.Current(t.Context())
	entered := make(chan struct{})
	resume := make(chan struct{})
	d.asking = func() { close(entered); <-resume }
	key := connector.NewSecret("fixture-runtime-key-entered-0000")
	change := capability.KeyChange{TunnelID: "tunnel_entered", Key: &key, Binding: connector.KeyBinding{
		Revision: current.Count("revision"), ComputerID: current.Text("computer.computerId")}}
	result := make(chan capability.KeyAnswer, 1)
	go func() { result <- d.service.Configure(t.Context(), change) }()
	select {
	case <-entered:
	case early := <-result:
		t.Fatal(early)
	}
	edited, err := d.owner.Record(t.Context(), owner.RecordCommand{Asked: request.Asked{Kind: "general", Now: "2026-12-25T00:00:00.000Z",
		Input: []byte(`{"openAtLaunch":"activity","sidebarDefault":"rail","activityDetail":"technical"}`)}})
	close(resume)
	got := <-result
	must(t, err)
	if edited.Status != owner.Done || edited.Document.Count("revision") == current.Count("revision") {
		t.Fatal("the record did not move", edited.Status, edited.Code)
	}
	if got.Status != connector.RecordRefused || slices.Contains(d.events, "key:store") || !slices.Contains(d.events, "begin") {
		t.Fatal(got, d.events)
	}
}
