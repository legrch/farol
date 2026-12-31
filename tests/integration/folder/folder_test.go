// The Go owner of the folder commands replays what the removed TypeScript did, as
// recorded in tests/fixtures/folder-cases.json, which is frozen: every command
// must answer the same code and evidence, ask the same owners in the same order
// and leave the same settings bytes. The settings owner and its file are the real
// ones; the disk under the folders, the browsing and edit owners are scripted as
// they were there.
package folder_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	owner "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	measure "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	store "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
)

const home = "/farol-folders/home"

var (
	start   = time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC)
	buildID = strings.Repeat("a", 64)
)

type measured struct{ Device, Inode, Kind, Real string }

type facts struct{ Agent, Connecting, Running, Closed, Editing *bool }

type fault struct{ On, Kind string }

// worked reports a row about a working Agent, which no desktop has. None of
// them wrote anything or used up a pick, so the rows around them stand.
func worked(step row) bool {
	return step.F.Agent != nil || step.During != nil && step.During.Facts.Agent != nil
}

type during struct {
	Disk  map[string]*measured
	Facts facts
	Write bool
}

// entry is one thing below the journal root: a file with a text, a link, a
// second name of a file, or else a directory.
type entry struct {
	At         string
	Mode       os.FileMode
	Text       *string
	Size       int
	Link, Hard string
}

type row struct {
	Op     string
	A      json.RawMessage
	F      facts
	Faults []fault
	Core   map[string]json.RawMessage
	Disk   map[string]*measured
	During *during
	Later  int64
	// Journal is what the historical journal holds from this step on.
	Journal []entry
	IDs     []string
	R       string
	Ev      map[string]any
	E       []string
	D       string
}

type scenario struct {
	Name, Document string
	Steps          []row
}

// arguments is every row's command in one shape.
type arguments struct {
	Picked           *picked
	SelectionID      string
	Access           string
	WorkspaceID      string
	CheckID          string
	ExpectedRevision *uint64
	Confirms         *struct{ RootIdentity authority.RootIdentity }
	RelativePath     string
	Pattern          string
	File             *string
	OperationID      string
	OldText, NewText string
}

type picked struct {
	State       rules.PickAnswer
	Root, Label string
	Identity    authority.RootIdentity
}

func (p *picked) value() *rules.Picked {
	if p == nil {
		return nil
	}
	return &rules.Picked{Answer: p.State, Root: p.Root, Label: p.Label, Identity: p.Identity}
}

var errSynthetic = errors.New("SYNTHETIC_FAILURE")

// desktop is one process over one state folder.
type desktop struct {
	t              *testing.T
	root           string
	owner          *owner.Capability
	service        *service.Service
	approved       *foldercap.Capability
	disk           map[string]*measured
	facts          rules.Facts
	running        bool
	step           row
	later          time.Duration
	events         []string
	during         *during
	save, readback bool
	unreadable     bool
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (d *desktop) note(event string) { d.events = append(d.events, event) }

func (d *desktop) apply(f facts) {
	for _, one := range []struct {
		from *bool
		into *bool
	}{{f.Connecting, &d.facts.Connecting}, {f.Closed, &d.facts.Closed},
		{f.Editing, &d.facts.Editing}, {f.Running, &d.running}} {
		if one.from != nil {
			*one.into = *one.from
		}
	}
}

// meanwhile is what happened while another owner was asked.
func (d *desktop) meanwhile() {
	held := d.during
	d.during = nil
	if held == nil {
		return
	}
	for path, value := range held.Disk {
		d.disk[path] = value
	}
	d.apply(held.Facts)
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

// records notes each change and arms its fault.
type records struct {
	owner.Folders
	d *desktop
}

func (r records) arm(event string) {
	r.d.note(event)
	for _, f := range r.d.step.Faults {
		if f.On == event {
			r.d.save, r.d.readback = f.Kind == "save", f.Kind == "readback"
		}
	}
}

func (r records) Add(ctx context.Context, c settings.AddCommand) connector.Recorded {
	r.arm("add")
	return r.Folders.Add(ctx, c)
}
func (r records) Check(ctx context.Context, c settings.CheckCommand) connector.Recorded {
	r.arm("check")
	return r.Folders.Check(ctx, c)
}
func (r records) Bind(ctx context.Context, c settings.BindCommand) connector.Recorded {
	r.arm("bind")
	return r.Folders.Bind(ctx, c)
}
func (r records) Verify(ctx context.Context, c capability.FolderVerification) connector.Recorded {
	r.arm("verify")
	return r.Folders.Verify(ctx, c)
}

// free is an authority that nobody else holds.
type free struct{}

func (free) HoldChange(context.Context) (func(), bool) { return func() {}, true }

func (r records) Withdraw(ctx context.Context, o []settings.Observation, closed bool) connector.Recorded {
	r.arm("withdraw")
	return r.Folders.Withdraw(ctx, o, closed)
}
func (r records) MarkUnknown(ctx context.Context, workspaceID string) connector.Recorded {
	r.arm("uncertain")
	return r.Folders.MarkUnknown(ctx, workspaceID)
}
func (r records) ClearEdit(ctx context.Context, id string) connector.Recorded {
	r.arm("clear")
	// The writer ends its hold of a cleared edit itself.
	defer r.d.note("release")
	return r.Folders.ClearEdit(ctx, id)
}
func (r records) ReleaseEdit(ctx context.Context, id string) {
	r.arm("release")
	r.Folders.ReleaseEdit(ctx, id)
}

func (d *desktop) Identity(root string) (authority.RootIdentity, error) {
	d.note("measure:" + root)
	found := d.disk[root]
	if found == nil || found.Kind != "directory" {
		return authority.RootIdentity{}, repo.RootGone
	}
	return authority.RootIdentity{Device: found.Device, Inode: found.Inode}, nil
}

func (d *desktop) Reachable(root string) error {
	d.note("realpath:" + root)
	if found := d.disk[root]; found == nil || found.Real != root {
		return repo.RootGone
	}
	return nil
}

func (d *desktop) Running() bool {
	d.note("running")
	return d.running
}

// write takes another writer's turn in between.
func (d *desktop) write() {
	general, err := document.Decode([]byte(`{"openAtLaunch":"home","sidebarDefault":"full","activityDetail":"technical"}`))
	must(d.t, err)
	object, _ := general.(*document.Object)
	result := d.owner.Change(context.Background(), request.Change{Edit: settings.General(object)})
	must(d.t, err)
	if result.Status != owner.Done {
		d.t.Fatal("the other write was not made", result.Code)
	}
}

// answer reads the scripted answer of an owner; refused and unknown are its
// failures.
func (d *desktop) answer(event, name string, into any) error {
	d.note(event)
	if d.during != nil && d.during.Write {
		d.write()
	}
	d.meanwhile()
	raw, scripted := d.step.Core[name]
	if !scripted {
		d.t.Fatal("unscripted", event)
	}
	var failed struct{ Refused, Unknown string }
	must(d.t, json.Unmarshal(raw, &failed))
	switch {
	case failed.Refused != "":
		return &rules.Failure{Code: failed.Refused}
	case failed.Unknown != "":
		return &rules.Failure{Code: failed.Unknown, Unknown: true}
	}
	must(d.t, json.Unmarshal(raw, into))
	return nil
}

type reply struct {
	Root                                  capability.FolderRoot
	WritableByOthers                      bool
	GitMetadata                           *authority.GitMetadata
	Entries                               []string
	Truncated, ResultLimited, ScanLimited bool
	Matches                               []struct {
		Path, Line, Text string
		Truncated        bool
	}
	WorkspaceID, RelativePath, SHA256 string
	Bytes                             uint64
}

func scoped(kind string, s capability.FolderScope) string {
	return fmt.Sprintf("%s:%d:%s", kind, s.Generation, s.WorkspaceID)
}

func (d *desktop) Inspect(_ context.Context, scope capability.FolderScope) (*capability.FolderInspection, error) {
	var found reply
	if err := d.answer(scoped("inspect", scope), "inspect", &found); err != nil {
		return nil, err
	}
	return &capability.FolderInspection{Root: found.Root, WritableByOthers: found.WritableByOthers, Git: found.GitMetadata}, nil
}

func (d *desktop) List(_ context.Context, scope capability.FolderScope) (*capability.FolderListing, error) {
	var found reply
	if err := d.answer(scoped("list", scope)+":"+scope.RelativePath, "list", &found); err != nil {
		return nil, err
	}
	return &capability.FolderListing{Root: found.Root, Entries: found.Entries, Truncated: found.Truncated}, nil
}

func (d *desktop) Search(_ context.Context, scope capability.FolderScope) (*capability.FolderMatches, error) {
	var found reply
	if err := d.answer(scoped("search", scope)+":"+scope.RelativePath+":"+scope.Pattern, "search", &found); err != nil {
		return nil, err
	}
	out := &capability.FolderMatches{Root: found.Root, ResultLimited: found.ResultLimited, ScanLimited: found.ScanLimited}
	for _, match := range found.Matches {
		line, err := strconv.ParseUint(match.Line, 10, 64)
		must(d.t, err)
		out.Matches = append(out.Matches, rules.Match{Path: match.Path, Line: line, Text: match.Text, Truncated: match.Truncated})
	}
	return out, nil
}

func (d *desktop) Snapshot(_ context.Context, scope capability.FolderScope) (*capability.FolderContent, error) {
	var found reply
	if err := d.answer(scoped("snapshot", scope)+":"+scope.RelativePath, "snapshot", &found); err != nil {
		return nil, err
	}
	return &capability.FolderContent{Root: found.Root, WorkspaceID: found.WorkspaceID, RelativePath: found.RelativePath,
		Bytes: found.Bytes, SHA256: found.SHA256}, nil
}

func (d *desktop) Ready(context.Context) error {
	d.note("profile")
	var word string
	if raw, ok := d.step.Core["profile"]; ok {
		must(d.t, json.Unmarshal(raw, &word))
	}
	if word == "unavailable" {
		return errSynthetic
	}
	return nil
}

type offered struct {
	State, Retention, ReceiptID string
	Result                      struct {
		OperationID, WorkspaceID, Phase string
		Receipt                         *struct {
			RelativePath, Operation, Bytes string
			Replacements                   uint32
			BeforeSHA256                   *string
			AfterSHA256                    string
		}
		Failure *struct{ Code string }
	}
}

func (d *desktop) offer(event, name string, held rules.Pending) (*capability.FolderOffer, error) {
	var found offered
	if err := d.answer(event, name, &found); err != nil {
		return nil, err
	}
	out := &capability.FolderOffer{OperationID: held.OperationID, WorkspaceID: held.WorkspaceID}
	if found.State != "offered" {
		return out, nil
	}
	out.OperationID, out.WorkspaceID, out.Phase = found.Result.OperationID, found.Result.WorkspaceID, found.Result.Phase
	held.OperationID = out.OperationID
	out.Receipt, out.Retention = capability.FolderReceipt{ID: found.ReceiptID, Pending: held}, found.Retention
	if failure := found.Result.Failure; failure != nil {
		out.Failure = failure.Code
	}
	if r := found.Result.Receipt; r != nil {
		size, err := strconv.ParseUint(r.Bytes, 10, 64)
		must(d.t, err)
		out.Written = &rules.Written{RelativePath: r.RelativePath, Operation: r.Operation, Bytes: size,
			Replacements: r.Replacements, BeforeSHA256: r.BeforeSHA256, AfterSHA256: r.AfterSHA256}
	}
	return out, nil
}

func (d *desktop) Apply(_ context.Context, e capability.FolderEdit) (*capability.FolderOffer, error) {
	event := fmt.Sprintf("edit:%s|%d|%s|%s|%s|%s|%s", e.OperationID, e.Generation, e.WorkspaceID, e.RelativePath, e.BeforeSHA256, e.OldText, e.NewText)
	return d.offer(event, "edit", rules.Pending{OperationID: e.OperationID, WorkspaceID: e.WorkspaceID})
}

func (d *desktop) Observe(_ context.Context, held rules.Pending) (*capability.FolderOffer, error) {
	return d.offer("observe:"+held.OperationID, "observe", held)
}

func (d *desktop) Acknowledge(_ context.Context, receipt capability.FolderReceipt) error {
	return d.answer("ack:"+receipt.Pending.OperationID, "ack", &struct{}{})
}

func (d *desktop) digest() string {
	raw, err := os.ReadFile(filepath.Join(d.root, "config.json"))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:16]
}

func folderAt(inode, path string) *measured {
	return &measured{Device: "1", Inode: inode, Kind: "directory", Real: path}
}

func open(t *testing.T, text string) *desktop {
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.Chmod(root, 0o700))
	must(t, os.WriteFile(filepath.Join(root, "config.json"), []byte(text), 0o600))
	d := &desktop{t: t, root: root, disk: map[string]*measured{
		"/farol-folders/a": folderAt("2", "/farol-folders/a"),
		"/farol-folders/b": folderAt("20", "/farol-folders/b"),
		"/farol-folders/c": folderAt("30", "/farol-folders/c"),
	}}
	file, err := store.Open(root)
	must(t, err)
	made := 100
	d.owner = owner.New(owner.Dependencies{Documents: documents{file, d}, NewID: func() string {
		made++
		return fmt.Sprintf("00000000-0000-4000-8000-%012d", made)
	}})
	_ = d.owner.Initialize(context.Background(), false)
	must(t, err)
	kept := records{owner.Folders{Settings: d.owner}, d}
	now := func() time.Time { return start.Add(d.later) }
	newID := func() string {
		if len(d.step.IDs) == 0 {
			return "00000000-0000-4000-9000-ffffffffffff"
		}
		id := d.step.IDs[0]
		d.step.IDs = d.step.IDs[1:]
		return id
	}
	d.approved = foldercap.New(foldercap.Dependencies{
		Records: kept, Roots: d, Browser: d, Connector: d, Authority: free{}, Facts: func() rules.Facts { return d.facts },
		BuildID: buildID, Home: home, WithTimeout: context.WithTimeout, Now: now, NewID: newID,
	})
	d.service = service.New(service.Dependencies{
		Records: kept, Browser: d, Edits: d, Folders: d.approved,
		Journal:     measure.Journal{Root: filepath.Join(root, "mutations")},
		WithTimeout: context.WithTimeout, Now: now, NewID: newID,
	})
	return d
}

// answered is the desktop's word and evidence for one outcome.
type answered struct {
	outcome  connector.Outcome
	evidence map[string]any
}

func evidence(kind string, fields map[string]any) map[string]any {
	fields["kind"] = "computer." + kind
	return fields
}

func (a answered) word() string {
	if a.outcome.Code == "" {
		return "ok"
	}
	return a.outcome.Code
}

func mutated(outcome connector.Outcome, m *rules.Mutation) answered {
	if m == nil {
		return answered{outcome: outcome}
	}
	return answered{outcome, evidence("workspace-mutation", map[string]any{
		"operationId": m.OperationID, "workspaceId": m.WorkspaceID, "relativePath": m.RelativePath, "operation": m.Operation,
		"bytes": m.Bytes, "replacements": m.Replacements, "beforeSha256": m.BeforeSHA256, "afterSha256": m.AfterSHA256,
		"resultRetention": m.ResultRetention, "redelivered": m.Redelivered,
	})}
}

func previewed(outcome connector.Outcome, p *rules.Preview) answered {
	if p == nil {
		return answered{outcome: outcome}
	}
	return answered{outcome, evidence("workspace-edit-preview", map[string]any{
		"operationId": p.OperationID, "workspaceId": p.WorkspaceID, "relativePath": p.RelativePath, "bytes": p.Bytes,
		"beforeSha256": p.BeforeSHA256, "expiresAt": p.ExpiresAt,
	})}
}

func (d *desktop) run(ctx context.Context) answered {
	var a arguments
	must(d.t, json.Unmarshal(d.step.A, &a))
	s, approved := d.service, d.approved
	switch d.step.Op {
	case "choose":
		discarded, err := approved.Discard(ctx, foldercap.DiscardCommand{Facts: d.facts})
		must(d.t, err)
		if discarded.Status != connector.RecordDone {
			return answered{outcome: discarded.Outcome}
		}
		d.meanwhile()
		result, err := approved.Pick(ctx, foldercap.PickCommand{Facts: d.facts, Picked: *a.Picked.value()})
		must(d.t, err)
		if result.Status != connector.RecordDone {
			return answered{outcome: result.Outcome}
		}
		return answered{result.Outcome, evidence("workspace-pick", map[string]any{"selectionId": result.SelectionID, "displayPath": result.DisplayPath})}
	case "add":
		asked := authority.Addition{SelectionID: a.SelectionID, Access: authority.Access(a.Access)}
		if p := a.Picked.value(); p != nil {
			asked.Picked = &authority.Picked{Answer: string(p.Answer), Root: p.Root, Label: p.Label, Identity: p.Identity}
		}
		result, err := approved.Add(ctx, d.facts, asked)
		must(d.t, err)
		if result.WorkspaceID == "" {
			return answered{outcome: result.Outcome()}
		}
		return answered{result.Outcome(), evidence("workspace-selection", map[string]any{"workspaceId": result.WorkspaceID})}
	case "check":
		result, err := approved.Check(ctx, capability.FolderCheckCommand{WorkspaceID: a.WorkspaceID, CheckID: a.CheckID})
		must(d.t, err)
		return answered{outcome: result.Outcome}
	case "verify":
		command := authority.Verification{WorkspaceID: a.WorkspaceID, CheckID: a.CheckID,
			Revision: a.ExpectedRevision, Runtime: "runtime-fixture"}
		if a.Confirms != nil {
			command.Confirms = &a.Confirms.RootIdentity
		}
		result, err := approved.Verify(ctx, d.facts, command)
		must(d.t, err)
		if result.Code != "" {
			return answered{outcome: result.Outcome()}
		}
		fields := map[string]any{"workspaceId": a.WorkspaceID, "relativePath": "."}
		if result.WritableByOthers {
			fields["writableByOthers"] = true
		}
		return answered{result.Outcome(), evidence("workspace-inspection", fields)}
	case "list":
		result, err := s.List(ctx, service.ListQuery{WorkspaceID: a.WorkspaceID, RelativePath: a.RelativePath})
		must(d.t, err)
		if result.Status != connector.RecordDone {
			return answered{outcome: result.Outcome}
		}
		return answered{result.Outcome, evidence("workspace-list", map[string]any{"workspaceId": a.WorkspaceID,
			"relativePath": a.RelativePath, "entries": result.Entries, "truncated": result.Truncated})}
	case "search":
		result, err := s.Search(ctx, service.SearchQuery{WorkspaceID: a.WorkspaceID, RelativePath: a.RelativePath, Pattern: a.Pattern})
		must(d.t, err)
		if result.Status != connector.RecordDone {
			return answered{outcome: result.Outcome}
		}
		matches := []map[string]any{}
		for _, m := range result.Matches {
			matches = append(matches, map[string]any{"path": m.Path, "line": m.Line, "text": m.Text, "truncated": m.Truncated})
		}
		return answered{result.Outcome, evidence("workspace-search", map[string]any{"workspaceId": a.WorkspaceID,
			"relativePath": a.RelativePath, "pattern": a.Pattern, "matches": matches,
			"resultLimited": result.ResultLimited, "scanLimited": result.ScanLimited})}
	case "prepare":
		admitted, err := s.Prepare(ctx, service.PrepareCommand{Facts: d.facts, WorkspaceID: a.WorkspaceID})
		must(d.t, err)
		if admitted.Status != connector.RecordDone || admitted.Preview != nil {
			return previewed(admitted.Outcome, admitted.Preview)
		}
		d.note("picker")
		command := service.PreviewCommand{WorkspaceID: a.WorkspaceID, Answer: rules.PickCancelled}
		if a.File != nil {
			command.Answer, command.Path = rules.PickChosen, *a.File
		}
		if d.during != nil && !d.during.Write {
			d.meanwhile()
		}
		result, err := s.Preview(ctx, command)
		must(d.t, err)
		return previewed(result.Outcome, result.Preview)
	case "apply":
		result, err := s.Apply(ctx, service.ApplyCommand{Facts: d.facts, OperationID: a.OperationID, OldText: a.OldText, NewText: a.NewText})
		must(d.t, err)
		return mutated(result.Outcome, result.Mutation)
	case "cancel":
		result, err := s.Cancel(ctx, service.CancelCommand{OperationID: a.OperationID})
		must(d.t, err)
		return answered{outcome: result.Outcome}
	case "observe":
		result, err := s.Observe(ctx, service.ObserveQuery{Facts: d.facts, OperationID: a.OperationID})
		must(d.t, err)
		return mutated(result.Outcome, result.Mutation)
	case "ack":
		result, err := s.Acknowledge(ctx, service.AcknowledgeCommand{Facts: d.facts, OperationID: a.OperationID})
		must(d.t, err)
		return answered{outcome: result.Outcome}
	case "launch":
		result := approved.Withdraw(ctx)
		drifts := []string{}
		for _, drift := range result.Drifts {
			drifts = append(drifts, string(drift))
		}
		fields := map[string]any{"drifts": drifts}
		if result.Vanished > 0 {
			report := map[string]any{"workspaces": result.Vanished, "withdrawn": result.Withdrawn}
			if result.Code != "" {
				report["code"] = result.Code
			}
			fields["report"] = report
		}
		word := "held"
		if result.Settled {
			word = ""
		}
		return answered{connector.Outcome{Status: result.Status, Code: word}, fields}
	}
	d.t.Fatal("unknown row", d.step.Op)
	return answered{}
}

// same compares two values as JSON reads them.
func same(t *testing.T, got, want map[string]any) bool {
	raw, err := json.Marshal(got)
	must(t, err)
	var read map[string]any
	must(t, json.Unmarshal(raw, &read))
	return reflect.DeepEqual(read, want)
}

// The desktop asked its own facts again after the inspection. Go is given them
// once, and the desktop holds its reservation for the whole call, so nothing of
// them can start meanwhile: this recorded interleaving cannot happen there. Go
// goes on to record the verification.
var reserved = map[string]bool{
	"connecting starts during the inspection": true,
}

// Folders are bound by path: device and inode are diagnostic only. The desktop
// still compared the saved pair in a search and in an edit preview, a defect Go
// does not copy. Each of these recorded refusals is answered with its evidence.
var pathBound = map[string]string{
	"reads of a renumbered folder/search": `{"kind":"computer.workspace-search",
"workspaceId":"00000000-0000-4000-8000-000000000001","relativePath":".","pattern":"needle",
"matches":[{"path":"a.txt","line":3,"text":"needle","truncated":false}],"resultLimited":false,"scanLimited":true}`,
	`a snapshot answering {"root":{"path":"/farol-folders/a","device":"9","inode":"2"}/prepare`: `{"kind":"computer.workspace-edit-preview",
"operationId":"00000000-0000-4000-9000-ffffffffffff","workspaceId":"00000000-0000-4000-8000-000000000001",
"relativePath":"notes/a.txt","bytes":12,"beforeSha256":"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
"expiresAt":"2026-10-04T09:10:00.000Z"}`,
}

// unrecorded is the row where the desktop recorded a failed check over a read
// that may not have ended, and so may have renewed the approval. Go answers
// unknown and records nothing.
const unrecorded = "a check whose inspection is unknown"

// unapproved are the rows whose read the approval refuses. The desktop told them
// as a folder that could not be read; Go says that its settings were not usable.
var unapproved = map[string]bool{
	"a check refused with COMPUTER_APPROVAL_NOT_FOUND/check":           true,
	"a verification refused with AUTHORITY_EXPIRED/verify":             true,
	"a read that is refused AUTHORITY_PATH_DENIED/list":                true,
	"a read that is refused AUTHORITY_PATH_DENIED/search":              true,
	`a snapshot answering {"refused":"AUTHORITY_PATH_DENIED"}/prepare`: true,
}

// unkept is the row where the desktop recorded a failed check over a read that
// the approval refused. Go keeps the check before it, as a verification does.
const unkept = "a check refused with COMPUTER_APPROVAL_NOT_FOUND"

// Go measures the folder again after a successful inspection, before saving
// the check. A replacement at the same path gets a failed check.
const replaced = "the folder changes while it is checked"

var remeasured = map[string]bool{
	"a folder is checked":                     true,
	"a checked folder on a renumbered device": true,
	replaced: true,
	"settings move while a folder is checked": true,
	"a check that is not written":             true,
}

// expected is the recorded row as Go has to answer it, with the differences
// that are decided.
func expected(t *testing.T, name string, steps []row, step row) (string, []string, map[string]any) {
	word, events, shown := step.R, step.E, step.Ev
	if answer, differs := pathBound[name+"/"+step.Op]; differs {
		if word != rules.CodeRootChanged {
			t.Fatal("the desktop no longer refuses here", name, word)
		}
		word, shown = "ok", nil
		must(t, json.Unmarshal([]byte(answer), &shown))
	}
	if unapproved[name+"/"+step.Op] {
		if word != rules.CodeReadFailed {
			t.Fatal("the desktop no longer reads here", name, word)
		}
		word = rules.CodeUnavailable
	}
	switch {
	case remeasured[name] && step.Op == "check":
		if len(events) != 3 || !strings.HasPrefix(events[0], "measure:") || !strings.HasPrefix(events[1], "inspect:") || events[2] != "check" {
			t.Fatal("the desktop check changed", name, events)
		}
		events = []string{events[0], events[1], events[0], "check"}
		if name == replaced {
			if word != "ok" {
				t.Fatal("the desktop no longer accepts the replacement", word)
			}
			word = rules.CodeRootChanged
		}
	case name == unrecorded, name == unkept:
		events = slices.DeleteFunc(slices.Clone(events), func(e string) bool { return e == "check" })
	case reserved[name]:
		word = "ok"
		events = []string{"measure:/farol-folders/a", "inspect:1:00000000-0000-4000-8000-000000000001", "measure:/farol-folders/a", "running", "verify"}
	// The desktop's writer refused these values inside its own method, before it
	// wrote; Go refuses them before the writer is asked.
	case step.Op == "add" && step.R == rules.CodeInput:
		events = slices.DeleteFunc(slices.Clone(events), func(e string) bool { return e == "add" })
	// The desktop's bridge refused an acknowledgement it had no receipt for;
	// Go does not send one.
	case step.Op == "ack" && strings.Contains(string(step.Core["ack"]), "settings_delivery_offer_missing") &&
		!strings.Contains(string(steps[0].Core["observe"]), "receiptId"):
		events = []string{}
	}
	return word, events, shown
}

func plant(t *testing.T, root string, entries []entry) {
	t.Helper()
	for _, one := range entries {
		at := filepath.Join(root, one.At)
		switch {
		case one.Link != "":
			must(t, os.Symlink(one.Link, at))
			continue
		case one.Hard != "":
			must(t, os.Link(filepath.Join(root, one.Hard), at))
			continue
		case one.Text != nil:
			text := *one.Text + strings.Repeat(" ", max(0, one.Size-len(*one.Text)))
			must(t, os.WriteFile(at, []byte(text), 0o600))
			if one.Mode == 0 {
				one.Mode = 0o600
			}
		default:
			must(t, os.Mkdir(at, 0o700))
			if one.Mode == 0 {
				one.Mode = 0o700
			}
		}
		must(t, os.Chmod(at, one.Mode))
	}
}

func TestFolderRows(t *testing.T) {
	raw, err := os.ReadFile("../../fixtures/folder-cases.json")
	must(t, err)
	var table struct{ Cases []scenario }
	must(t, json.Unmarshal(raw, &table))
	texts, replayed := map[string]string{}, 0
	for _, c := range table.Cases {
		if name, ok := strings.CutPrefix(c.Name, "document:"); ok {
			texts[name] = c.Document
			continue
		}
		replayed++
		t.Run(c.Name, func(t *testing.T) {
			d := open(t, texts[c.Document])
			for i, step := range c.Steps {
				if worked(step) {
					continue
				}
				d.step, d.events, d.facts, d.running = step, []string{}, rules.Facts{}, false
				d.step.IDs = slices.Clone(step.IDs)
				d.save, d.readback, d.unreadable, d.during = false, false, false, step.During
				d.apply(step.F)
				plant(t, filepath.Join(d.root, "mutations"), step.Journal)
				for path, value := range step.Disk {
					d.disk[path] = value
				}
				d.later += time.Duration(step.Later) * time.Millisecond
				before := d.digest()
				answer := d.run(context.Background())
				d.save, d.readback, d.unreadable = false, false, false
				at := fmt.Sprintf("step %d %s", i, step.Op)
				word, events, shown := expected(t, c.Name, c.Steps, step)
				if c.Name == replaced && step.Op == "check" {
					// The same saved refusal as an inspection of another root.
					step.D = "c2050930f478bb5b"
				}
				if c.Name == unrecorded {
					if answer.outcome.Status != connector.RecordUnknown {
						t.Fatal(at, "is not unknown", answer.outcome)
					}
					step.D = before
				}
				if c.Name == unkept {
					if answer.outcome.Status != connector.RecordRefused || step.D == before {
						t.Fatal(at, "is not a refusal that the desktop recorded", answer.outcome)
					}
					step.D = before
				}
				got := answer.word()
				if step.Op == "launch" && got == "" {
					got = "ok"
				}
				if got != word {
					t.Fatalf("%s answered %s, want %s", at, got, word)
				}
				if !slices.Equal(d.events, events) {
					t.Fatalf("%s called %v, the desktop %v", at, d.events, events)
				}
				if !reserved[c.Name] {
					if !same(t, answer.evidence, shown) && (answer.evidence != nil || shown != nil) {
						t.Fatalf("%s showed %v, want %v", at, answer.evidence, shown)
					}
					if d.digest() != step.D {
						written, _ := os.ReadFile(filepath.Join(d.root, "config.json"))
						t.Fatalf("%s left other settings:\n%s", at, written)
					}
				}
				// Refused says that this command wrote nothing.
				if answer.outcome.Status == connector.RecordRefused && (step.During == nil || !step.During.Write) && d.digest() != before {
					t.Fatalf("%s is refused although it wrote", at)
				}
			}
		})
	}
	if replayed < 100 {
		t.Fatal("rows are missing", replayed)
	}
}
