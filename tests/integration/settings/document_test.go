// The Go owner of the settings document replays what the desktop did while it
// wrote the file itself, as recorded in
// tests/fixtures/settings-document-cases.json. The recording is frozen: its
// generator went with that writer. Every call must answer the same code, ask the serving authority the same things in the same order, leave
// the same bytes in config.json and show the same document.
package settings_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	service "github.com/legrch/farol/modules/computer/app/services/settings"
	"github.com/legrch/farol/modules/computer/desktop/policy"
	"github.com/legrch/farol/modules/computer/domain/admission"
	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/modules/computer/domain/settings"
	store "github.com/legrch/farol/modules/computer/infra/repos/settings"
)

var scope = settings.Scope{ProfileID: "00000000-0000-4000-8000-00000000f00d", OwnerID: "owner-desktop"}

type setup struct {
	From, Base64, State string
	Text                *string
	Pad                 int
}

type row struct {
	M           string
	A           []json.RawMessage
	C, Now      string
	Tasks       bool
	Fault, R, D string
	V           string
	E           []string
	Plan        json.RawMessage
}

type scenario struct {
	Name  string
	Setup setup
	Steps []row
}

// answered is the service's result; no answer is an error.
func answered[T any](result *T, err error) *T {
	if err != nil {
		panic(err)
	}
	return result
}

// desktop is one process over one state folder.
type desktop struct {
	t       *testing.T
	root    string
	service *service.Service
	file    *store.File
	events  []string
	step    row
	armed   bool
	newID   string
}

func digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:16]
}

func (d *desktop) fileDigest() string {
	raw, err := os.ReadFile(filepath.Join(d.root, "config.json"))
	if err != nil {
		return ""
	}
	return digest(raw)
}

var errSynthetic = errors.New("SYNTHETIC_FAILURE")

// faults is the real store with the failures a row recorded.
type faults struct {
	*store.File
	d *desktop
}

func (f faults) Save(next *document.Object, fence repo.DocumentFence) (bool, error) {
	if f.d.step.Fault == "save" {
		return false, errSynthetic
	}
	attempted, err := f.File.Save(next, fence)
	if f.d.step.Fault == "readback" && attempted && err == nil {
		f.d.armed = true
	}
	return attempted, err
}

func (f faults) Load() (*document.Object, error) {
	if f.d.armed {
		f.d.armed = false
		f.d.events = append(f.d.events, "readback-failed")
		return nil, errSynthetic
	}
	return f.File.Load()
}

func (f faults) SaveConditional(expected, next *document.Object, fence repo.DocumentFence) repo.DocumentWrite {
	if f.d.step.Fault == "save" {
		return repo.DocumentWrite{Publication: repo.DocumentNotWritten}
	}
	written := f.File.SaveConditional(expected, next, fence)
	if f.d.step.Fault == "readback" && written.Publication == repo.DocumentCommitted {
		f.d.events = append(f.d.events, "readback-failed")
		f.File.Fence()
		return repo.DocumentWrite{Publication: repo.DocumentUnknown}
	}
	return written
}

func (d *desktop) Withdraw(context.Context) (peer.DocumentPublisher, error) {
	if d.step.Fault == "withdraw" {
		d.events = append(d.events, "withdraw-failed")
		return nil, errSynthetic
	}
	d.events = append(d.events, "withdraw:"+d.fileDigest())
	return d, nil
}

// Served is not part of the recorded calls.
func (d *desktop) Served() peer.Served { return peer.Served{Kind: peer.ServedNone} }
func (d *desktop) Behind() bool        { return false }

func (d *desktop) Publish(_ context.Context, saved *document.Object) error {
	if d.step.Fault == "publish" {
		d.events = append(d.events, "publish-failed")
		return errSynthetic
	}
	d.events = append(d.events, "publish:"+d.fileDigest()+":"+digest(document.Compact(saved)))
	return nil
}

func (d *desktop) Changed(context.Context, *document.Object, *document.Object) (bool, error) {
	d.events = append(d.events, "compare")
	return d.step.Tasks, nil
}

func (d *desktop) Ready(context.Context, uint64, any) bool { return true }

// Approved is a profile's first run here.
func (d *desktop) Approved(context.Context) (bool, error) { return false, nil }

func (d *desktop) start(ctx context.Context) service.Status {
	file, err := store.Open(d.root)
	if err != nil {
		d.t.Fatal(err)
	}
	d.file = file
	d.service = service.New(service.Dependencies{
		Documents: faults{file, d}, History: d, Tasks: d, Models: d, Delivery: true, WithTimeout: context.WithTimeout,
		NewID: func() string { return d.newID },
	})
	loaded := answered(d.service.Initialize(ctx, service.InitializeCommand{})).Status
	answered(d.service.Attach(ctx, service.AttachCommand{Authority: d}))
	return loaded
}

func (d *desktop) snapshot(ctx context.Context) (*document.Object, string) {
	shown := answered(d.service.Snapshot(ctx, service.SnapshotQuery{}))
	if shown.Document == nil {
		return nil, shown.Error
	}
	return shown.Document, ""
}

func (d *desktop) view(ctx context.Context) string {
	held, fault := d.snapshot(ctx)
	value := document.New(document.Pair{Key: "status", Value: "error"}, document.Pair{Key: "error", Value: fault})
	if held != nil {
		value = document.New(document.Pair{Key: "status", Value: "ready"}, document.Pair{Key: "settings", Value: held})
	}
	return digest(document.Compact(value))
}

// arg reads one argument; a call without it keeps the zero value.
func (d *desktop) arg(at int, into any) {
	if at >= len(d.step.A) {
		return
	}
	if err := json.Unmarshal(d.step.A[at], into); err != nil {
		d.t.Fatalf("%s argument %d: %v", d.step.M, at, err)
	}
}

func (d *desktop) object(at int) *document.Object {
	value, err := document.Decode(d.step.A[at])
	if err != nil {
		d.t.Fatal(err)
	}
	object, _ := value.(*document.Object)
	return object
}

func (d *desktop) text(at int) string {
	var text string
	d.arg(at, &text)
	return text
}

// rule is the change of the recorded command; a row the desktop refused before
// it asked any rule has none.
func (d *desktop) rule() settings.Change {
	if d.step.C == "" {
		return func(*document.Object) (*document.Object, error) { return nil, errSynthetic }
	}
	change, err := policy.Change([]byte(d.step.C))
	if err != nil {
		d.t.Fatal(err)
	}
	return change
}

// shape is the change the desktop asks for in place of each method.
func (d *desktop) shape() (kind string, input []byte, revision *uint64) {
	object := func(pairs ...document.Pair) []byte { return document.Compact(document.New(pairs...)) }
	arg := func(at int) any {
		var value any
		if at < len(d.step.A) {
			value = d.object(at)
		}
		return value
	}
	raw := func(at int) []byte {
		if at >= len(d.step.A) {
			return []byte("{}")
		}
		return d.step.A[at]
	}
	failure := func() []byte { return object(document.Pair{Key: "failure", Value: d.text(0)}) }
	switch d.step.M {
	case "updateGeneral":
		return "general", raw(0), nil
	case "recordChatGptObservation":
		var preserve bool
		d.arg(1, &preserve)
		return "observeChatGpt", object(document.Pair{Key: "observation", Value: arg(0)},
			document.Pair{Key: "preserve", Value: preserve}), nil
	case "markSetupVisited":
		return "visitStep", object(document.Pair{Key: "step", Value: d.text(0)}), nil
	case "setSetupJourney":
		var complete bool
		d.arg(1, &complete)
		return "journey", document.Compact(d.object(0).With("complete", complete)), nil
	case "recordCodexHost":
		return "codexHost", raw(0), nil
	case "recordCodexHostFailure":
		return "codexHostFailure", failure(), nil
	case "clearCodexHost":
		return "clearCodexHost", []byte("{}"), nil
	case "recordCodexHostLiveVerification":
		return "codexLive", raw(0), nil
	case "recordCodexAgentVerification":
		return "codexAgent", raw(0), nil
	case "recordCodexAgentFailure":
		return "codexAgentFailure", failure(), nil
	case "recordCodexHostLiveFailure":
		return "codexLiveFailure", failure(), nil
	case "clearCodexTaskRoute":
		return "clearCodexRoute", []byte("{}"), nil
	case "recordCodexTaskRoute":
		if len(d.step.A) > 1 {
			d.arg(1, &revision)
		}
		return "codexRoute", raw(0), revision
	case "recordComputerVerification":
		var observed struct{ ExpectedRevision *uint64 }
		d.arg(2, &observed)
		revision = observed.ExpectedRevision
	}
	if d.step.C == "" {
		return "", nil, revision
	}
	var rule struct {
		Kind  string
		Input json.RawMessage
	}
	if err := json.Unmarshal([]byte(d.step.C), &rule); err != nil {
		d.t.Fatal(err)
	}
	return rule.Kind, rule.Input, revision
}

// command reads the change at the boundary; a row the desktop refused before it
// asked any rule has nothing to send.
func (d *desktop) command() policy.Run {
	kind, input, revision := d.shape()
	if kind == "" {
		return nil
	}
	now := d.step.Now
	if d.step.C != "" {
		var rule struct{ Now string }
		if json.Unmarshal([]byte(d.step.C), &rule) == nil {
			now = rule.Now
		}
	}
	run, err := policy.Command(policy.Asked{Kind: kind, Now: now, Revision: revision, Input: input})
	if err != nil {
		return nil
	}
	return run
}

type journalEntry struct {
	Backend, OperationID, ProfileID, WorkspaceID, RelativePath string
	ComputerGeneration                                         string
	BeforeSHA256                                               string `json:"beforeSHA256"`
	SubmittedAt                                                string
}

func pending(t *testing.T, entry *journalEntry) *settings.Pending {
	if entry == nil {
		return nil
	}
	generation, err := strconv.ParseUint(entry.ComputerGeneration, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return &settings.Pending{OperationID: entry.OperationID, ProfileID: entry.ProfileID, WorkspaceID: entry.WorkspaceID,
		RelativePath: entry.RelativePath, ComputerGeneration: generation, BeforeSHA256: entry.BeforeSHA256, SubmittedAt: entry.SubmittedAt}
}

var publications = map[repo.DocumentPublication]string{
	repo.DocumentCommitted: "committed", repo.DocumentNotWritten: "not_written", repo.DocumentUnknown: "unknown",
}

func (d *desktop) replace(ctx context.Context) string {
	var change struct {
		Expected struct {
			Revision string
			Current  struct{ ProfileID, OwnerID, ComputerID, Generation string }
			Pending  *journalEntry

			VerificationInvalidated bool
		}
		Next                   *journalEntry
		InvalidateVerification bool
	}
	d.arg(0, &change)
	number := func(text string) uint64 {
		n, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			d.t.Fatal(err)
		}
		return n
	}
	expected := change.Expected
	return publications[answered(d.service.Replace(ctx, service.ReplaceCommand{
		Scope: scope,
		Expected: settings.Slot{Revision: number(expected.Revision), ProfileID: expected.Current.ProfileID,
			OwnerID: expected.Current.OwnerID, ComputerID: expected.Current.ComputerID,
			Generation: number(expected.Current.Generation), Pending: pending(d.t, expected.Pending),
			Invalidated: expected.VerificationInvalidated},
		Next: pending(d.t, change.Next), Invalidate: change.InvalidateVerification,
	})).Publication]
}

func (d *desktop) stop(ctx context.Context) (string, service.Status) {
	var selection settings.Selection
	d.arg(0, &selection)
	var admitted journal.StopSettingsPlan
	result := answered(d.service.Stop(ctx, service.StopCommand{
		Selection: selection, Rule: d.rule(), Current: func() bool { return true },
		Admit: func(_ context.Context, plan journal.StopSettingsPlan) error {
			admitted = plan
			d.events = append(d.events, "intent")
			return nil
		},
	}))
	var recorded struct {
		journal.StopSettingsPlan
		Plan    *journal.StopSettingsPlan
		Receipt journal.StopSettingsReceipt
	}
	if d.step.Plan != nil {
		if err := json.Unmarshal(d.step.Plan, &recorded); err != nil {
			d.t.Fatal(err)
		}
		want := recorded.StopSettingsPlan
		if recorded.Plan != nil {
			want = *recorded.Plan
		}
		if admitted != want || result.Status == service.Done && result.Receipt != recorded.Receipt {
			d.t.Fatalf("the stop plan differs:\n%+v\n%+v\nreceipt %+v\n%+v", admitted, want, result.Receipt, recorded.Receipt)
		}
	}
	return map[service.Status]string{service.Done: "committed", service.Refused: "not_written", service.Unknown: "unknown"}[result.Status], result.Status
}

// run makes the row's call and answers the desktop's word for the result with
// the service's status, where the call has one.
func (d *desktop) run(ctx context.Context) (string, service.Status) {
	word := func(outcome service.Outcome) (string, service.Status) {
		if outcome.Status == service.Done {
			return "ok", outcome.Status
		}
		return outcome.Code, outcome.Status
	}
	switch d.step.M {
	case "initialize":
		d.newID = d.text(0)
		loaded := d.start(ctx)
		if _, fault := d.snapshot(ctx); fault != "" {
			return fault, loaded
		}
		return "ok", loaded
	case "deliveryRead":
		return answered(d.service.Read(ctx, service.ReadQuery{Scope: scope})).Status, 0
	case "deliveryFence":
		if answered(d.service.Cut(ctx, service.CutCommand{})).Status == service.Done {
			return "ok", 0
		}
		return "failed", 0
	case "deliveryReplace":
		return d.replace(ctx), 0
	case "originalStop":
		return d.stop(ctx)
	case "clearPendingWorkspaceEdit":
		return word(answered(d.service.Clear(ctx, service.ClearCommand{OperationID: d.text(0)})).Outcome)
	}
	// A change of the authority is the owner's write, which ends what a refused
	// one held back. Where the recorded desktop asked nothing, the owner here
	// would still publish an owed approval: the replay keeps to what was recorded.
	if kind, _, _ := d.shape(); admission.Applied(kind) && len(d.step.E) > 0 {
		ctx = service.ByOwner(ctx)
	}
	run := d.command()
	if run == nil {
		// The desktop refused before it asked any rule: the row holds no
		// command to send, and the owner answers for its own state.
		_, _, revision := d.shape()
		return word(answered(d.service.Change(ctx, service.ChangeCommand{Rule: d.rule(), Revision: revision})).Outcome)
	}
	outcome, err := run(ctx, d.service)
	if err != nil {
		d.t.Fatal(err)
	}
	return word(outcome)
}

// status is what a recorded answer means: a call the desktop refused after the
// file changed, or after a serving or readback call failed, is unknown.
func status(step row, changed bool) service.Status {
	if step.R == "ok" || step.R == "committed" {
		return service.Done
	}
	for _, event := range step.E {
		if strings.HasSuffix(event, "-failed") {
			return service.Unknown
		}
	}
	if changed {
		return service.Unknown
	}
	return service.Refused
}

func prepare(t *testing.T, name string, setup setup, sources map[string][]byte) string {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(root, "state")
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Mkdir(root, 0o700))
	target, other := filepath.Join(root, "config.json"), filepath.Join(root, "other")
	var raw []byte
	present := true
	switch {
	case setup.Base64 != "":
		raw, err = base64.StdEncoding.DecodeString(setup.Base64)
		must(err)
	case setup.Text != nil:
		raw = []byte(*setup.Text + strings.Repeat(" ", setup.Pad))
	case setup.From != "":
		raw = sources[setup.From]
		if raw == nil {
			t.Fatalf("no file of %q", setup.From)
		}
	default:
		present = false
	}
	if present && name != "rich" {
		sources[name] = raw
	}
	switch {
	case setup.State == "directory":
		must(os.Mkdir(target, 0o700))
	case setup.State == "symlink":
		must(os.WriteFile(other, raw, 0o600))
		must(os.Symlink(other, target))
	case present:
		must(os.WriteFile(target, raw, 0o600))
		if setup.State == "mode" {
			must(os.Chmod(target, 0o644))
		}
		if setup.State == "hardlink" {
			must(os.Link(target, other))
		}
	}
	switch setup.State {
	case "legacy":
		must(os.WriteFile(filepath.Join(root, "product-settings.json"), []byte("{}"), 0o600))
	case "readonly":
		must(os.Chmod(root, 0o500))
		t.Cleanup(func() { _ = os.Chmod(root, 0o700) })
	case "open-root":
		must(os.Chmod(root, 0o755))
	}
	return root
}

func TestDocumentRows(t *testing.T) {
	raw, err := os.ReadFile("../../fixtures/settings-document-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct{ Cases []scenario }
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	sources := map[string][]byte{}
	walked := 0
	for _, c := range table.Cases {
		ok := t.Run(c.Name, func(t *testing.T) {
			d := &desktop{t: t, root: prepare(t, c.Name, c.Setup, sources)}
			ctx := t.Context()
			last := d.fileDigest()
			for at, step := range c.Steps {
				d.step, d.events, d.armed = step, nil, false
				got, answered := d.run(ctx)
				file := d.fileDigest()
				where := c.Name + " step " + strconv.Itoa(at) + " " + step.M
				if got != step.R {
					t.Fatalf("%s: answered %s, the desktop %s", where, got, step.R)
				}
				if events := strings.Join(d.events, " "); events != strings.Join(step.E, " ") {
					t.Fatalf("%s: asked %q, the desktop %q", where, events, strings.Join(step.E, " "))
				}
				if file != step.D {
					held, _ := d.snapshot(ctx)
					t.Fatalf("%s: the file differs\n%s", where, document.Indented(held))
				}
				if view := d.view(ctx); view != step.V {
					held, fault := d.snapshot(ctx)
					t.Fatalf("%s: the snapshot differs: %s\n%s", where, fault, document.Indented(held))
				}
				if want := status(step, file != last); answered != 0 && answered != want {
					t.Fatalf("%s: status %d, want %d (%s)", where, answered, want, got)
				}
				last = file
				if strings.HasPrefix(c.Name, "walk/") {
					walked++
				}
				if strings.HasPrefix(c.Name, "held/") && at == 0 {
					if err := os.Chmod(d.root, 0o700); err != nil {
						t.Fatal(err)
					}
				}
			}
			if c.Name == "rich" {
				saved, err := os.ReadFile(filepath.Join(d.root, "config.json"))
				if err != nil {
					t.Fatal(err)
				}
				sources["rich"] = saved
			}
		})
		if !ok {
			return
		}
	}
	if walked < 2000 {
		t.Fatalf("the walk replayed %d changes", walked)
	}
}
