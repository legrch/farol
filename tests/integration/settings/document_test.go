// The Go owner of the settings document replays what the desktop did while it
// wrote the file itself, as recorded in
// tests/fixtures/settings-document-cases.json. We replayed the remaining calls
// against 49592c382 before updating the rows for the new connector.
// Each call must return the recorded code, ask the serving authority the same
// things in the same order, leave the same bytes in config.json and show
// the same document.
//
// Go differs from it on purpose in four places of the document:
//
//   - setup.chatgpt.observedAt: every page observation is dated, so that
//     redelivery cannot undo a later sign-out or check;
//
//   - nativeHosts.taskRoute: a check of the Codex host which is refused or
//     cannot run sets the route aside, where the desktop removed it, and a later
//     check may take it back;
//
//   - setup.hosts.unavailable: the sentence for an unsupported version names a
//     version and not a build;
//
//   - computer.workspaces[].accessCheck.rootIdentity: when two folders share an
//     ID, Go saves the first folder's measured identity in its successful check,
//     where the desktop saved the second folder's identity.
//
// It also holds what a refused change was to take away until that change is made
// or the owner keeps the saved settings. The desktop ended that with his next
// change, so the replay keeps the settings before it.
//
// The desktop also judged whether setup was complete. Go judges it now, over the
// document and the sign-in; the replay keeps the judgement that was recorded.
//
// Clearing a route moves the revision even when the profile has none. The
// recorded desktop kept the same revision, so the replay follows its clear.
// The startup suite exercises the current command through the desktop wire.
//
// It also recorded a check of a native Agent, a change the product no longer
// makes (agent_test.go).
//
// The rows where the four places show are listed in settings-document-differs.json with
// the digest of what Go does there. Each of them must still be the recorded row
// once the four are undone. Every other row is the recording's.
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

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

var scope = settings.Scope{
	ProfileID: "00000000-0000-4000-8000-00000000f00d",
	OwnerID:   "owner-desktop",
}

type setup struct {
	From   string
	Base64 string
	State  string
	Text   *string
	Pad    int
}

type row struct {
	M     string
	A     []json.RawMessage
	C     string
	Now   string
	Tasks bool
	Fault string
	R     string
	D     string
	V     string
	E     []string
	Plan  json.RawMessage
}

type scenario struct {
	Name  string
	Setup setup
	Steps []row
}

// desktop is one process over one state folder.
type desktop struct {
	t       *testing.T
	root    string
	service *settingscap.Capability
	file    *settingsrepo.Repo
	events  []string
	// plain are the same calls with the four differences undone, and dropped
	// the routes the desktop removed while Go keeps them.
	plain       []string
	sharedCheck string
	dropped     map[string]bool
	step        row
	armed       bool
	newID       string
}

func digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:16]
}

// The sentence of an unsupported version, as the desktop wrote it and as Go
// does where it is given no version.
const (
	recordedSentence = "This Codex build does not expose the required bounded App Server contract."
	ownSentence      = "This Codex version is not supported yet."
)

// undone is a document without the four places where Go differs.
func (d *desktop) undone(held *document.Object) *document.Object {
	held = held.Without("setup.chatgpt.observedAt")
	if held.Text("setup.hosts.unavailable") == ownSentence {
		held = held.With("setup.hosts.unavailable", recordedSentence)
	}
	if d.sharedCheck != "" {
		folders := held.List("computer.workspaces")
		first := -1
		for i, entry := range folders {
			folder, _ := entry.(*document.Object)
			if folder.Text("workspaceId") != d.sharedCheck {
				continue
			}
			if first < 0 {
				first = i
				continue
			}
			checked := folders[first].(*document.Object)
			if checked.At("accessCheck") != nil && folder.At("rootIdentity") != nil {
				folders[first] = checked.With("accessCheck.rootIdentity", folder.At("rootIdentity"))
				held = held.With("computer.workspaces", folders)
			}
			break
		}
	}
	route := held.At("nativeHosts.taskRoute")
	if route == nil {
		return held
	}
	// A route is the same choice whatever host generation it was taken back at.
	chosen := string(document.Compact(route.With("hostGeneration", nil)))
	if at := route.Count("hostGeneration"); at != 0 && at < held.Count("nativeHosts.generation") {
		d.dropped[chosen] = true
	}
	if !d.dropped[chosen] {
		return held
	}
	return held.With("nativeHosts.taskRoute", nil)
}

// undoneFile is the digest of config.json without the four differences.
func (d *desktop) undoneFile() string {
	raw, err := os.ReadFile(filepath.Join(d.root, "config.json"))
	if err != nil {
		return ""
	}
	value, err := document.Decode(raw)
	if held, _ := value.(*document.Object); err == nil && held != nil {
		if plain := d.undone(held); plain != held {
			return digest(document.File(plain))
		}
	}
	return digest(raw)
}

// told records one call, and the same call without the four differences.
func (d *desktop) told(event, plain string) {
	d.events = append(d.events, event)
	d.plain = append(d.plain, plain)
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
	*settingsrepo.Repo
	d *desktop
}

func (f faults) SaveDocument(p repoport.SaveDocumentParams) (bool, error) {
	if f.d.step.Fault == "save" {
		return false, errSynthetic
	}
	attempted, err := f.Repo.SaveDocument(p)
	if f.d.step.Fault == "readback" && attempted && err == nil {
		f.d.armed = true
	}
	return attempted, err
}

func (f faults) LoadDocument() (*document.Object, error) {
	if f.d.armed {
		f.d.armed = false
		f.d.told("readback-failed", "readback-failed")
		return nil, errSynthetic
	}
	return f.Repo.LoadDocument()
}

func (f faults) ReplaceDocument(p repoport.ReplaceDocumentParams) repoport.DocumentWrite {
	if f.d.step.Fault == "save" {
		return repoport.DocumentWrite{Written: document.NotWritten}
	}
	written := f.Repo.ReplaceDocument(p)
	if f.d.step.Fault == "readback" && written.Written == document.Committed {
		f.d.told("readback-failed", "readback-failed")
		f.Repo.FenceDocument()
		return repoport.DocumentWrite{Written: document.Unknown}
	}
	return written
}

func (d *desktop) Withdraw(context.Context) (peerport.DocumentPublisher, error) {
	if d.step.Fault == "withdraw" {
		d.told("withdraw-failed", "withdraw-failed")
		return nil, errSynthetic
	}
	d.told("withdraw:"+d.fileDigest(), "withdraw:"+d.undoneFile())
	return d, nil
}

// Served is not part of the recorded calls.
func (d *desktop) Served() settings.Served    { return settings.Served{Kind: settings.ServedNone} }
func (d *desktop) Hold(context.Context) error { return nil }

func (d *desktop) Amend(context.Context, peerport.AmendParams) (bool, error) {
	return false, nil
}

func (d *desktop) Publish(_ context.Context, params peerport.PublishParams) (bool, error) {
	saved := params.Saved

	if d.step.Fault == "publish" {
		d.told("publish-failed", "publish-failed")
		return false, errSynthetic
	}
	d.told("publish:"+d.fileDigest()+":"+digest(document.Compact(saved)),
		"publish:"+d.undoneFile()+":"+digest(document.Compact(d.undone(saved))))
	return true, nil
}

func (d *desktop) Changed(context.Context, peerport.ChangedParams) (bool, error) {
	d.told("compare", "compare")
	return d.step.Tasks, nil
}

// HasApproval is a profile's first run here.
func (d *desktop) HasApproval(context.Context) (bool, error) { return false, nil }

func (d *desktop) start(ctx context.Context) settingscap.Status {
	file, err := settingsrepo.Open(d.root)
	if err != nil {
		d.t.Fatal(err)
	}
	d.file = file
	d.service = settingscap.New(settingsfixture.Complete(settingscap.Deps{
		BuildID:   "build",
		Documents: faults{file, d},
		Held:      file.Held(),
		Timers:    systemclock.System{},
		History:   d,
		Tasks:     d,
		Delivery:  true,
		Deadlines: systemclock.System{},
		IDs:       fixtureIDs(func() string { return d.newID }),
	}))
	loaded := d.service.Initialize(ctx, false).Status
	d.service.Attach(d)
	return loaded
}

func (d *desktop) snapshot(ctx context.Context) (*document.Object, string) {
	shown := d.service.Snapshot(ctx)
	if shown.Document == nil {
		return nil, shown.Error
	}
	return shown.Document, ""
}

// view is the digest of what is shown, and of the same without the four
// differences.
func (d *desktop) view(ctx context.Context) (string, string) {
	held, fault := d.snapshot(ctx)
	if held == nil {
		shown := shownAs(nil, fault)
		return shown, shown
	}
	return shownAs(held, fault), shownAs(d.undone(held), fault)
}

func shownAs(held *document.Object, fault string) string {
	value := document.New(document.Pair{
		Key:   "status",
		Value: "error",
	}, document.Pair{
		Key:   "error",
		Value: fault,
	})
	if held != nil {
		value = document.New(document.Pair{
			Key:   "status",
			Value: "ready",
		}, document.Pair{
			Key:   "settings",
			Value: held,
		})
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
	return ruled(d.t, d.step.C)
}

// ruled is the change of one recorded command by the rule it names.
func ruled(t *testing.T, command string) settings.Change {
	t.Helper()
	value, err := document.Decode([]byte(command))
	read, _ := value.(*document.Object)
	if err != nil || read == nil {
		t.Fatal(command, err)
	}
	change, err := request.Decide(read.Text("kind"), read.Text("now"), read.At("input"))
	if err != nil {
		t.Fatal(command, err)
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
	failure := func() []byte {
		return object(document.Pair{
			Key:   "failure",
			Value: d.text(0),
		})
	}
	switch d.step.M {
	case "updateGeneral":
		return "general", raw(0), nil
	case "recordChatGptObservation":
		var preserve bool
		d.arg(1, &preserve)
		return "observeChatGpt", object(document.Pair{
			Key:   "observation",
			Value: arg(0),
		},
			document.Pair{
				Key:   "preserve",
				Value: preserve,
			}), nil
	case "markSetupVisited":
		return "visitStep", object(document.Pair{
			Key:   "step",
			Value: d.text(0),
		}), nil
	case "setSetupJourney":
		return "journey", document.Compact(d.object(0).With("signIn", nil)), nil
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
		return routeRow, raw(0), nil
	case "recordComputerVerification":
		var observed struct {
			ExpectedRevision *uint64
		}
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

// run makes one change that was read.
type run func(context.Context) (settingscap.Outcome, error)

// makes binds the recorded desktop's checks to the writer for this row.
func (d *desktop) makes(change request.Change) run {
	switch d.step.M {
	case "setSetupJourney":
		// The row records the desktop's judgement, not the sign-in used today.
		var complete bool
		d.arg(1, &complete)
		change.Proof = func(*document.Object) bool { return complete }
	case "clearCodexTaskRoute":
		// The recorded desktop kept the same revision without a route.
		change.Supersedes = false
	}
	return func(ctx context.Context) (settingscap.Outcome, error) {
		return d.service.Change(ctx, change), nil
	}
}

// command reads the change at the boundary; a row the desktop refused before it
// asked any rule has nothing to send.
func (d *desktop) command() run {
	kind, input, revision := d.shape()
	if kind == "" {
		return nil
	}
	now := d.step.Now
	if d.step.C != "" {
		var rule struct {
			Now string
		}
		if json.Unmarshal([]byte(d.step.C), &rule) == nil {
			now = rule.Now
		}
	}
	if run, ok := d.retiredRun(kind, input, now); ok {
		return run
	}
	if kind == routeRow {
		return d.routed(input)
	}
	if kind == "codexHost" || kind == "codexHostFailure" {
		return d.checkedCodex(kind, input, now)
	}
	change, err := request.Asked{
		Kind:     kind,
		Now:      now,
		Revision: revision,
		Input:    input,
	}.Command("")
	if err != nil {
		return nil
	}
	return d.makes(change)
}

// checkedCodex is the change that the owner of the settings makes of a check, for
// what the desktop recorded of its own.
func (d *desktop) checkedCodex(kind string, input []byte, now string) run {
	value, err := document.Decode(input)
	must(d.t, err)
	read, _ := value.(*document.Object)
	if kind == "codexHostFailure" {
		if failure := read.Text("failure"); failure != "unreachable" && failure != "unsupported" {
			return nil
		}
		return d.makes(request.Change{
			Rule:          settings.HostFailed(read.Text("failure"), read.Text("version")),
			SkipUnchanged: true,
			Host:          true,
		})
	}
	if _, held := read.Member("taskSource"); !held {
		read = read.With("taskSource", nil)
	}
	if read, err = document.Host(read); err != nil {
		return nil
	}
	host := settings.Host{
		ExecutablePath:   read.Text("executablePath"),
		ExecutableSHA256: read.Text("executableSha256"),
		Version:          read.Text("version"),
		Protocol:         read.Text("protocol"),
		SchemaSHA256:     read.Text("schemaSha256"),
		BuildID:          read.Text("buildId"),
		TaskSource:       read.At("taskSource"),
	}
	return d.makes(request.Change{
		Rule: settings.RecordHost(host, now),
		Host: true,
	})
}

type journalEntry struct {
	Backend            string
	OperationID        string
	ProfileID          string
	WorkspaceID        string
	RelativePath       string
	ComputerGeneration string
	BeforeSHA256       string `json:"beforeSHA256"`
	SubmittedAt        string
}

func pending(t *testing.T, entry *journalEntry) *delivery.Pending {
	if entry == nil {
		return nil
	}
	generation, err := strconv.ParseUint(entry.ComputerGeneration, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return &delivery.Pending{
		Backend:            delivery.Backend,
		OperationID:        entry.OperationID,
		ProfileID:          entry.ProfileID,
		WorkspaceID:        entry.WorkspaceID,
		RelativePath:       entry.RelativePath,
		ComputerGeneration: generation,
		BeforeSHA256:       entry.BeforeSHA256,
		SubmittedAt:        entry.SubmittedAt,
	}
}

var publications = map[document.Written]string{
	document.Committed:  "committed",
	document.NotWritten: "not_written",
	document.Unknown:    "unknown",
}

func (d *desktop) replace(ctx context.Context) string {
	var change struct {
		Expected struct {
			Revision string
			Current  struct {
				ProfileID  string
				OwnerID    string
				ComputerID string
				Generation string
			}
			Pending *journalEntry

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
	// The rows were recorded before the slot said that a folder has passed its
	// check. What they expected of it is what the document held.
	var shown delivery.Snapshot
	if held, _ := d.snapshot(ctx); held != nil {
		shown, _ = settings.Project(held, scope)
	}
	return publications[d.service.Replace(ctx, settingscap.Replacing{
		Scope: scope,
		Expected: delivery.Snapshot{
			Revision: number(expected.Revision),
			Current: delivery.Identity{
				ProfileID:  expected.Current.ProfileID,
				OwnerID:    expected.Current.OwnerID,
				ComputerID: expected.Current.ComputerID,
				Generation: number(expected.Current.Generation),
			},
			Pending:                 pending(d.t, expected.Pending),
			VerificationInvalidated: expected.VerificationInvalidated,
			Checked:                 shown.Checked,
		},
		Next:       pending(d.t, change.Next),
		Invalidate: change.InvalidateVerification,
	}).Written]
}

func (d *desktop) stop(ctx context.Context) (string, settingscap.Status) {
	var selection settings.Selection
	d.arg(0, &selection)
	// The window selects the document it is shown, and the journal binds it and
	// the next one by their digests. Where Go's differ, the desktop's are those
	// of the same documents without the four differences.
	digests := map[string]string{}
	undigested := func(held *document.Object) string {
		own := settings.DocumentDigest(held)
		digests[own] = settings.DocumentDigest(d.undone(held))
		return own
	}
	if held, _ := d.snapshot(ctx); held != nil {
		if own := undigested(held); digests[own] == selection.ExpectedDigest {
			selection.ExpectedDigest = own
		}
	}
	rule := d.rule()
	var admitted journal.StopSettingsPlan
	result := d.service.Stop(ctx, settingscap.StopParams{
		Selection: selection,
		Rule: func(held *document.Object) (*document.Object, error) {
			next, err := rule(held)
			if err == nil {
				parsed, err := document.Parse(next)
				if err == nil {
					undigested(parsed)
				}
			}
			return next, err
		},
		Admit: func(_ context.Context, plan journal.StopSettingsPlan) error {
			admitted = plan
			d.told("intent", "intent")
			return nil
		},
		Current: func() bool { return true },
	})
	desktops := func(digest *string) {
		if theirs, ok := digests[*digest]; ok {
			*digest = theirs
		}
	}
	desktops(&admitted.ExpectedDigest)
	desktops(&admitted.NextDigest)
	desktops(&result.Receipt.DocumentDigest)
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
		if admitted != want || result.Status == settingscap.Done && result.Receipt != recorded.Receipt {
			d.t.Fatalf("the stop plan differs:\n%+v\n%+v\nreceipt %+v\n%+v", admitted, want, result.Receipt, recorded.Receipt)
		}
	}
	return map[settingscap.Status]string{
		settingscap.Done:    "committed",
		settingscap.Refused: "not_written",
		settingscap.Unknown: "unknown",
	}[result.Status], result.Status
}

// keeps is the owner's word for the saved settings, where a refused change of his
// is still held. The desktop took his next change for that.
func (d *desktop) keeps(ctx context.Context) {
	if !d.service.Snapshot(ctx).Withheld {
		return
	}
	step, events, plain, file := d.step, d.events, d.plain, d.fileDigest()
	d.step = row{}
	kept := d.service.Change(ctx, request.Change{Keep: true,
		Edit: func(held *document.Object) (*document.Object, error) { return held, nil }})
	if kept.Status != settingscap.Done || kept.Withheld || d.fileDigest() != file {
		d.t.Fatalf("keeping the saved settings: %v %s", kept.Status, kept.Code)
	}
	d.step, d.events, d.plain = step, events, plain
}

// run makes the row's call and answers the desktop's word for the result with
// the service's status, where the call has one.
func (d *desktop) run(ctx context.Context) (string, settingscap.Status) {
	word := func(outcome settingscap.Outcome) (string, settingscap.Status) {
		if outcome.Status == settingscap.Done {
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
		return d.service.Read(ctx, scope).Status, 0
	case "deliveryFence":
		if d.service.Cut(ctx).Status == settingscap.Done {
			return "ok", 0
		}
		return "failed", 0
	case "deliveryReplace":
		return d.replace(ctx), 0
	case "originalStop":
		return d.stop(ctx)
	case "clearPendingWorkspaceEdit":
		cleared := d.service.Clear(ctx, d.text(0))
		return word(settingscap.Outcome{
			Status: map[connector.RecordStatus]settingscap.Status{
				connector.RecordDone:    settingscap.Done,
				connector.RecordRefused: settingscap.Refused,
				connector.RecordUnknown: settingscap.Unknown,
			}[cleared.Status],
			Code: cleared.Code,
		})
	}
	// A change of the authority is the owner's write. Where the recorded desktop asked nothing, the owner here
	// would still publish an owed approval: the replay keeps to what was recorded.
	if kind, _, _ := d.shape(); (admission.Applied(kind) || kind == routeRow) && len(d.step.E) > 0 {
		ctx = context.WithValue(ctx, capabilityport.ByOwner{}, true)
		d.keeps(ctx)
	}
	change := d.command()
	if change == nil {
		// The desktop refused before it asked any rule: the row holds no
		// command to send, and the owner answers for its own state.
		_, _, revision := d.shape()
		return word(d.service.Change(ctx, request.Change{
			Rule:     d.rule(),
			Revision: revision,
		}))
	}
	outcome, err := change(ctx)
	if err != nil {
		d.t.Fatal(err)
	}
	return word(outcome)
}

// status is what a recorded answer means: a call the desktop refused after the
// file changed, or after a serving or readback call failed, is unknown.
func status(step row, changed bool) settingscap.Status {
	if step.R == "ok" || step.R == "committed" {
		return settingscap.Done
	}
	for _, event := range step.E {
		if strings.HasSuffix(event, "-failed") {
			return settingscap.Unknown
		}
	}
	if changed {
		return settingscap.Unknown
	}
	return settingscap.Refused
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
	var table struct {
		Cases []scenario
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile("../../fixtures/settings-document-differs.json")
	if err != nil {
		t.Fatal(err)
	}
	var differs struct {
		Rows map[string]map[string]string
	}
	if err := json.Unmarshal(raw, &differs); err != nil {
		t.Fatal(err)
	}
	listed, seen := 0, 0
	for _, rows := range differs.Rows {
		listed += len(rows)
	}
	sources := map[string][]byte{}
	walked := 0
	for _, c := range table.Cases {
		ok := t.Run(c.Name, func(t *testing.T) {
			d := &desktop{
				t:       t,
				root:    prepare(t, c.Name, c.Setup, sources),
				dropped: map[string]bool{},
			}
			ctx := t.Context()
			last := d.fileDigest()
			stopped := false
			for at, step := range c.Steps {
				if stopped = stopped && step.M != "initialize"; stopped {
					continue
				}
				d.step, d.events, d.plain, d.armed = step, nil, nil, false
				// Step 20 withdraws the saved check before removing both folders.
				if c.Name == "walk/18" && at == 18 && step.M == "recordFolderAccessCheck" {
					d.sharedCheck = d.text(0)
				}
				var before []byte
				if step.Fault == "withdraw" {
					if before, err = os.ReadFile(filepath.Join(d.root, "config.json")); err != nil {
						t.Fatal(err)
					}
				}
				got, answered := d.run(ctx)
				if c.Name == "walk/18" && at == 20 {
					d.sharedCheck = ""
				}
				file := d.fileDigest()
				where := c.Name + " step " + strconv.Itoa(at) + " " + step.M
				if strings.Join(d.events, " ") == "withdraw-failed" {
					// After a failed withdrawal the desktop showed no settings and
					// wrote nothing before its next start. Go shows them, and saves
					// what only takes access away: the replay goes on at that start,
					// from the file as it was.
					saved := got == "ok" && file != last && (step.M == "updateComputerCommands" && d.text(0) == "none" ||
						step.M == "recordComputerMutationOutcomeUnknown")
					if held, fault := d.snapshot(ctx); held == nil || !saved && (got != step.R || file != last) {
						t.Fatalf("%s: answered %s, the desktop %s; the file %s then %s; shown %q", where, got, step.R, last, file, fault)
					}
					if err := os.WriteFile(filepath.Join(d.root, "config.json"), before, 0o600); err != nil {
						t.Fatal(err)
					}
					stopped = true
					continue
				}
				if got != step.R {
					t.Fatalf("%s: answered %s, the desktop %s", where, got, step.R)
				}
				// A historical route replaces any route set aside by an earlier host check.
				if step.M == "recordCodexTaskRoute" && got == "ok" {
					clear(d.dropped)
				}
				events, calls := strings.Join(d.events, " "), strings.Join(step.E, " ")
				view, plainView := d.view(ctx)
				pinned := differs.Rows[c.Name][strconv.Itoa(at)]
				if events == calls && file == step.D && view == step.V {
					if pinned != "" {
						t.Fatalf("%s: listed as differing, and it is as recorded", where)
					}
				} else {
					held, fault := d.snapshot(ctx)
					if plain := strings.Join(d.plain, " "); plain != calls || d.undoneFile() != step.D || plainView != step.V {
						t.Fatalf("%s: differs beyond the four places: asked %q, the desktop %q\n%s\n%s",
							where, events, calls, fault, document.Indented(held))
					}
					if own := digest([]byte(events + "\n" + file + "\n" + view)); own != pinned {
						t.Logf("PIN|%s|%d|%s", c.Name, at, own)
						t.Errorf("%s: differs as %s, listed %q", where, own, pinned)
					}
					seen++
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
				// Derived profiles start from the historical file, before observations were dated.
				held, err := document.Read(saved)
				if err != nil {
					t.Fatal(err)
				}
				sources["rich"] = document.File(held.Without("setup.chatgpt.observedAt"))
			}
		})
		if !ok {
			return
		}
	}
	if seen != listed {
		t.Fatalf("%d rows differ, %d are listed", seen, listed)
	}
	// Count the surviving walk steps that reach the assertions between restarts.
	if walked != 1982 {
		t.Fatalf("the walk replayed %d changes", walked)
	}
}
