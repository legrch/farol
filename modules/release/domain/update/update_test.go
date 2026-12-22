package update

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The replay of the language-neutral scenario table shared with the TypeScript
// updater. What a row means is stated in its `about`. Ports only: the Go
// machine replaces the calls with effects and the answers with replies.

const scenarioTable = "../../../../tests/fixtures/release-updater-cases.json"

type scenario struct {
	Name  string           `json:"name"`
	Given string           `json:"given"`
	Ports []string         `json:"ports"`
	Steps []map[string]any `json:"steps"`
}

type table struct {
	Schema    string `json:"schema"`
	Constants struct {
		RecheckMs int64 `json:"recheckMs"`
	} `json:"constants"`
	Codes struct {
		Recheckable   []string `json:"recheckable"`
		ConfirmedOnly []string `json:"confirmedOnly"`
		Final         []string `json:"final"`
		Unresolved    []string `json:"unresolved"`
	} `json:"codes"`
	Values map[string]any      `json:"values"`
	Givens map[string]scenario `json:"givens"`
	Cases  []scenario          `json:"cases"`
}

// decoderRows test parsing that the Go types cannot express: a value that is not
// a boolean, a field that does not exist, a fraction or a bare value in place of
// a record. The later decoder owns them.
var decoderRows = []string{
	"automatic: rejects an invalid value or scope",
	"quit preference: a legacy boolean is not consent",
	"quit preference: a record with an extra field is not consent",
	"quit preference: an echo with an extra field is unknown and never rewritten",
	"quit preference: rejects a value that is not a boolean",
	"quit: a request of another shape claims nothing",
	"quit: an acceptance with an extra field is unknown and never sent again",
}

// fractionalReports are replayed rows with one progress report whose count is
// not an integer. Progress cannot hold it, so the decoder drops it: the step
// still has to show no call and no change.
var fractionalReports = []string{
	"download: publishes bounded, monotonic and throttled transfer progress",
	"download: progress with a fractional received count is dropped and the next valid one is published",
}

type difference struct {
	reason string
	steps  string
}

// differences are the only rows where Go answers differently, both towards
// safety. The steps replace the steps of the row.
var differences = map[string]difference{
	"check: pinned: an UNKNOWN discovery code without the flag is not fenced": {
		reason: "an UNKNOWN code leaves the outcome unknown with or without recoveryRequired",
		steps: `[
		 {"do":"check","manual":true,"reply":{"discover":[{"ok":false,"code":"UPDATE_DISCOVERY_OUTCOME_UNKNOWN"}]},
		  "calls":[["publish","$view.checking"],["discover"],["publish",{"phase":"failed","code":"UPDATE_DISCOVERY_OUTCOME_UNKNOWN","recoveryRequired":true}]],
		  "view":{"phase":"failed","code":"UPDATE_DISCOVERY_OUTCOME_UNKNOWN","recoveryRequired":true},"done":[["check"]]},
		 {"do":"check","manual":true,"calls":[],"done":[["check"]],
		  "view":{"phase":"failed","code":"UPDATE_DISCOVERY_OUTCOME_UNKNOWN","recoveryRequired":true}}]`,
	},
	"download: pinned: an UNKNOWN download code without the flag is not fenced": {
		reason: "an unknown staging outcome is never followed by another check or download",
		steps: `[
		 {"do":"download","reply":{"download":[{"ok":false,"code":"UPDATE_STAGING_OUTCOME_UNKNOWN"}]},
		  "calls":[["publish","$view.downloading"],["download"],["publish","$view.failed/UPDATE_STAGING_OUTCOME_UNKNOWN/fenced"]],
		  "view":"$view.failed/UPDATE_STAGING_OUTCOME_UNKNOWN/fenced","done":[["download"]]},
		 {"do":"check","manual":true,"calls":[],"view":"$view.failed/UPDATE_STAGING_OUTCOME_UNKNOWN/fenced","done":[["check"]]},
		 {"do":"download","calls":[],"view":"$view.failed/UPDATE_STAGING_OUTCOME_UNKNOWN/fenced","done":[["download"]]}]`,
	},
	"download: pinned: an UNKNOWN retention code without the flag is not fenced": {
		reason: "a retention that may have been committed is never repeated",
		steps: `[
		 {"do":"download","reply":{"download":["$download.a"],"retain":[{"ok":false,"code":"UPDATE_READY_COMMIT_UNKNOWN"}]},
		  "calls":[["publish","$view.downloading"],["download"],["retain","$update.a"],["publish",{"phase":"failed","code":"UPDATE_READY_COMMIT_UNKNOWN","recoveryRequired":true}]],
		  "view":{"phase":"failed","code":"UPDATE_READY_COMMIT_UNKNOWN","recoveryRequired":true},"done":[["download"]]},
		 {"do":"check","manual":true,"calls":[],"done":[["check"]],
		  "view":{"phase":"failed","code":"UPDATE_READY_COMMIT_UNKNOWN","recoveryRequired":true}}]`,
	},
	"handoff: pinned: an unrecognized restart status stays applying": {
		reason: "the helper may have accepted, so the answer is unknown rather than applying forever",
		steps: `[
		 {"do":"restart","reply":{"restart":[{"status":"lost"}]},
		  "calls":[["publish","$view.applying/2.0.0"],["restart","$update.a"],["publish","$view.failed/UPDATE_HANDOFF_UNKNOWN/fenced"]],
		  "view":"$view.failed/UPDATE_HANDOFF_UNKNOWN/fenced","done":[["restart"]]},
		 {"do":"restart","calls":[],"done":[["restart"]],"view":"$view.failed/UPDATE_HANDOFF_UNKNOWN/fenced"},
		 {"do":"restartConfirmed","version":"2.0.0","calls":[],"done":[["restartConfirmed"]],"view":"$view.failed/UPDATE_HANDOFF_UNKNOWN/fenced"},
		 {"do":"check","manual":true,"calls":[],"done":[["check"]],"view":"$view.failed/UPDATE_HANDOFF_UNKNOWN/fenced"},
		 {"do":"scheduledCheck","at":90000000,"calls":[],"done":[["scheduledCheck"]],"view":"$view.failed/UPDATE_HANDOFF_UNKNOWN/fenced"},
		 {"do":"restore","action":"recover","calls":[],"done":[["restore"]],"view":"$view.failed/UPDATE_HANDOFF_UNKNOWN/fenced"},
		 {"do":"restore","action":"rollback","calls":[],"done":[["restore"]],"view":"$view.failed/UPDATE_HANDOFF_UNKNOWN/fenced"},
		 {"do":"download","calls":[],"done":[["download"]],"view":"$view.failed/UPDATE_HANDOFF_UNKNOWN/fenced"}]`,
	},
}

func loadTable(t *testing.T) table {
	t.Helper()
	data, err := os.ReadFile(scenarioTable)
	if err != nil {
		t.Fatal(err)
	}
	var loaded table
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatal(err)
	}
	if loaded.Schema != "farol.release-updater-cases/1" {
		t.Fatalf("schema %q", loaded.Schema)
	}
	return loaded
}

// resolve replaces every $name with its value.
func (loaded table) resolve(t *testing.T, node any) any {
	switch value := node.(type) {
	case string:
		name, found := strings.CutPrefix(value, "$")
		if !found {
			return value
		}
		entry, ok := loaded.Values[name]
		if !ok {
			t.Fatalf("no value %s", value)
		}
		return loaded.resolve(t, entry)
	case []any:
		out := make([]any, len(value))
		for index := range value {
			out[index] = loaded.resolve(t, value[index])
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for key, entry := range value {
			out[key] = loaded.resolve(t, entry)
		}
		return out
	default:
		return value
	}
}

// --- decoding, strict: whatever the Go types cannot hold is an error ---

type record struct {
	fields map[string]any
	read   map[string]bool
	err    error
}

func open(value any) *record {
	fields, ok := value.(map[string]any)
	r := &record{fields: fields, read: map[string]bool{}}
	if !ok {
		r.err = fmt.Errorf("not a record: %v", value)
	}
	return r
}

func field[T any](r *record, name string) T {
	var zero T
	value, ok := r.fields[name]
	r.read[name] = true
	if !ok || value == nil {
		return zero
	}
	typed, ok := value.(T)
	if !ok {
		r.err = fmt.Errorf("%s: %v", name, value)
	}
	return typed
}

func (r *record) integer(name string) int64 {
	number := field[float64](r, name)
	if number != float64(int64(number)) {
		r.err = fmt.Errorf("%s is not an integer: %v", name, number)
	}
	return int64(number)
}

func (r *record) close() error {
	for name := range r.fields {
		if !r.read[name] && r.err == nil {
			r.err = fmt.Errorf("unknown field %s", name)
		}
	}
	return r.err
}

func decodePackage(value any) (Package, error) {
	outer := open(value)
	manifest := open(field[map[string]any](outer, "manifest"))
	out := Package{
		Handle:         field[string](outer, "handle"),
		Notes:          field[string](outer, "notes"),
		Version:        field[string](manifest, "version"),
		BuildID:        field[string](manifest, "buildId"),
		ArchiveSHA256:  field[string](manifest, "archiveSha256"),
		ArtifactSHA256: field[string](manifest, "artifactSha256"),
	}
	if err := manifest.close(); err != nil {
		return out, err
	}
	return out, outer.close()
}

func decodeAnswer(port EffectKind, value any) (Answer, error) {
	if fields, ok := value.(map[string]any); ok && fields["throws"] != nil {
		switch fields["throws"] {
		case "lost":
			return Lost{}, nil
		case "notice-timeout":
			return Expired{}, nil
		}
		return nil, fmt.Errorf("unknown failure %v", fields["throws"])
	}
	switch port {
	case Publish:
		if value == nil {
			return Done{}, nil
		}
		return nil, fmt.Errorf("publish answer %v", value)
	case Apply, ApplyQuitting, RestorePrevious:
		if value == nil {
			return Handoff{}, nil
		}
		r := open(value)
		out := Handoff{Status: HandoffStatus(field[string](r, "status")), Code: field[string](r, "code")}
		return out, r.close()
	case ReadAutomatic, WriteAutomatic, ReadQuitPreference, WriteQuitPreference:
		if value == nil {
			return Preference{}, nil
		}
		r := open(value)
		out := Preference{
			Status: PreferenceStatus(field[string](r, "status")), Enabled: field[bool](r, "enabled"),
			Scope: Scope(field[string](r, "scope")), Code: field[string](r, "code"),
		}
		return out, r.close()
	case DescribeNotice:
		r := open(value)
		out := Notice{Key: field[string](r, "key"), Seen: field[bool](r, "seen"), BlockedBy: field[string](r, "blockedBy")}
		return out, r.close()
	case Retain:
		if value == nil {
			return Done{}, nil
		}
	}
	r := open(value)
	if ok := field[bool](r, "ok"); !ok {
		refused := Refused{Code: field[string](r, "code")}
		if _, said := r.fields["recoveryRequired"]; said {
			refused.Recovery = NotRequired
			if field[bool](r, "recoveryRequired") {
				refused.Recovery = Required
			}
		}
		return refused, r.close()
	}
	switch port {
	case RecoverRetained:
		out := Restored{RollbackVersion: field[string](r, "rollbackVersion"), RecoveryVersion: field[string](r, "recoveryVersion")}
		if update := field[map[string]any](r, "update"); update != nil {
			staged, err := decodePackage(update)
			if err != nil {
				return nil, err
			}
			out.Retained, out.Package = true, staged
		}
		return out, r.close()
	case Discover:
		out := Found{
			Available: field[bool](r, "available"), Version: field[string](r, "version"),
			BuildID: field[string](r, "buildId"), Deferred: field[bool](r, "deferred"), Notes: field[string](r, "notes"),
		}
		return out, r.close()
	case Transfer, Import:
		staged, err := decodePackage(field[map[string]any](r, "update"))
		if err != nil {
			return nil, err
		}
		return Staged{staged}, r.close()
	case SkipBuild, DeferBuild, MarkSeen, ResolveFailure:
		return Done{}, r.close()
	}
	return nil, fmt.Errorf("%s cannot answer %v", port, value)
}

func decodeCommand(value map[string]any) (Command, error) {
	r := open(value)
	command := Command{Kind: CommandKind(field[string](r, "do"))}
	command.Manual = field[bool](r, "manual")
	command.Version = field[string](r, "version")
	command.Action = Action(field[string](r, "action"))
	command.Key = field[string](r, "key")
	command.Enabled = field[bool](r, "enabled")
	command.Scope = Scope(field[string](r, "scope"))
	if _, ok := value["expectedBuildId"]; ok {
		command.Replacing, command.BuildID = true, field[string](r, "expectedBuildId")
	}
	if request := field[map[string]any](r, "request"); request != nil {
		inner := open(request)
		command.Request = QuitRequest{Kind: field[string](inner, "kind"), DeadlineAt: inner.integer("deadlineAt")}
		if err := inner.close(); err != nil {
			return command, err
		}
	}
	return command, r.close()
}

// --- rendering the Go values as the table writes them ---

func renderPreference(preference Preference) map[string]any {
	out := map[string]any{"status": string(preference.Status)}
	if preference.Status == Confirmed {
		out["enabled"] = preference.Enabled
		if preference.Scope != "" {
			out["scope"] = string(preference.Scope)
		}
		return out
	}
	out["code"] = preference.Code
	return out
}

// renderHeld is a preference as the view projects it: a fenced one is off.
func renderHeld(preference Preference) map[string]any {
	out := renderPreference(preference)
	if preference.Status != Confirmed {
		out["enabled"] = preference.Enabled
	}
	return out
}

func orNull(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func renderView(view View) map[string]any {
	out := map[string]any{"phase": string(view.Phase)}
	optional := func(name, value string) {
		if value != "" {
			out[name] = value
		}
	}
	switch view.Phase {
	case Idle:
		out["checkedAt"] = nil
		if view.Checked {
			out["checkedAt"] = view.CheckedAt
		}
		optional("rollbackVersion", view.RollbackVersion)
		optional("blockedBy", view.BlockedBy)
	case Recovery:
		out["version"], out["blockedBy"] = view.Version, orNull(view.BlockedBy)
	case Downloading:
		switch view.Progress.Stage {
		case Transferring:
			out["progress"] = map[string]any{"stage": "transferring", "receivedBytes": view.Progress.ReceivedBytes, "totalBytes": view.Progress.TotalBytes}
		case Verifying:
			out["progress"] = map[string]any{"stage": "verifying"}
		}
	case Available, Ready:
		out["version"], out["deferred"] = view.Version, view.Deferred
		if view.Phase == Ready {
			out["blockedBy"] = orNull(view.BlockedBy)
		}
		optional("notes", view.Notes)
	case Applying:
		out["version"] = view.Version
	case Failed:
		out["code"], out["recoveryRequired"] = view.Code, view.RecoveryRequired
		optional("rollbackVersion", view.RollbackVersion)
	}
	if view.Noticed {
		out["notice"] = map[string]any{"key": view.Notice.Key, "seen": view.Notice.Seen, "blockedBy": orNull(view.Notice.BlockedBy)}
	}
	if view.Automatic.Status != "" {
		out["automaticUpdatePreference"] = renderHeld(view.Automatic)
	}
	if view.OnQuit.Status != "" {
		out["installOnQuitPreference"] = renderHeld(view.OnQuit)
	}
	return out
}

func renderPackage(value Package) map[string]any {
	out := map[string]any{"handle": value.Handle, "manifest": map[string]any{
		"version": value.Version, "buildId": value.BuildID,
		"archiveSha256": value.ArchiveSHA256, "artifactSha256": value.ArtifactSHA256,
	}}
	if value.Notes != "" {
		out["notes"] = value.Notes
	}
	return out
}

func renderCall(effect Effect) []any {
	call := []any{string(effect.Kind)}
	switch effect.Kind {
	case Publish:
		return append(call, renderView(effect.View))
	case Retain:
		return append(call, renderPackage(effect.Package))
	case Apply:
		call = append(call, renderPackage(effect.Package))
		if effect.Confirmed != "" {
			call = append(call, map[string]any{"kind": "interrupt-browser", "version": effect.Confirmed})
		}
		return call
	case ApplyQuitting:
		return append(call, renderPackage(effect.Package), map[string]any{
			"kind": OrdinaryQuit, "deadlineAt": effect.DeadlineAt, "relaunch": false, "requestQuit": false,
		})
	case RestorePrevious:
		return append(call, string(effect.Action))
	case SkipBuild, DeferBuild:
		return append(call, effect.BuildID)
	case MarkSeen:
		return append(call, effect.Key)
	case WriteAutomatic:
		call = append(call, effect.Enabled)
		if effect.Scope != "" {
			call = append(call, string(effect.Scope))
		}
		return call
	case WriteQuitPreference:
		return append(call, effect.Enabled)
	case DescribeNotice:
		var version any
		if effect.Versioned {
			version = effect.Version
		}
		return append(call, renderView(effect.View), version, effect.Reuse)
	}
	return call
}

func renderReceipt(receipt Receipt) map[string]any {
	if receipt.Status == ReceiptAccepted {
		return map[string]any{"status": string(receipt.Status), "relaunch": false}
	}
	return map[string]any{"status": string(receipt.Status), "code": receipt.Code}
}

func renderCompletion(completion Completion) []any {
	out := []any{string(completion.Command)}
	switch {
	case completion.Failed:
		out = append(out, map[string]any{"rejects": completion.Code})
	case completion.Command == ApplyOnQuit:
		out = append(out, renderReceipt(completion.Receipt))
	case completion.Command == SetAutomatic || completion.Command == SetOnQuit:
		out = append(out, renderPreference(completion.Written))
	}
	return out
}

func renderQuit(quit QuitState) map[string]any {
	out := map[string]any{"status": string(quit.Status)}
	if quit.Status != QuitIdle {
		out["deadlineAt"] = quit.DeadlineAt
	}
	if quit.Status == QuitSettled {
		out["receipt"] = renderReceipt(quit.Receipt)
	}
	return out
}

func canonical(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// --- the driver that stands for the later service ---

type driver struct {
	t            *testing.T
	state        State
	eligibility  bool // the host has the eligibility query
	now          int64
	unreadable   bool
	calls, done  []any
	replies      map[string][]any
	held         map[EffectKind][]uint64
	queued       []Reply
	lastDownload uint64
	call         uint64
	fractional   bool // the row is listed in fractionalReports
	dropped      int
}

var portNames = map[string]func(*Ports){
	string(ReadAutomatic):       func(p *Ports) { p.ReadAutomatic = true },
	string(WriteAutomatic):      func(p *Ports) { p.WriteAutomatic = true },
	string(ReadQuitPreference):  func(p *Ports) { p.ReadOnQuit = true },
	string(WriteQuitPreference): func(p *Ports) { p.WriteOnQuit = true },
	string(DescribeNotice):      func(p *Ports) { p.Notice = true },
	string(MarkSeen):            func(p *Ports) { p.NoticeSeen = true },
	string(ResolveFailure):      func(p *Ports) { p.FailureResolved = true },
	string(Import):              func(p *Ports) { p.PrepareLocal = true },
	string(ApplyQuitting):       func(p *Ports) { p.ApplyOnQuit = true },
}

const eligibilityQuery = "canInstallOnNormalQuit"

func newDriver(t *testing.T, names []string) *driver {
	d := &driver{t: t, now: 1_000, held: map[EffectKind][]uint64{}}
	var ports Ports
	for _, name := range names {
		if name == eligibilityQuery {
			d.eligibility = true
			continue
		}
		set, ok := portNames[name]
		if !ok {
			t.Fatalf("no port %s", name)
		}
		set(&ports)
	}
	d.state = New(ports)
	return d
}

// next takes the scripted reply of a port, after any command it issues while the
// call is being made.
func (d *driver) next(port string) (any, bool) {
	if len(d.replies[port]) == 0 {
		return nil, false
	}
	answer := d.replies[port][0]
	d.replies[port] = d.replies[port][1:]
	if fields, ok := answer.(map[string]any); ok && fields["during"] != nil {
		d.issue(fields["during"].(map[string]any))
		return fields["then"], true
	}
	return answer, true
}

func (d *driver) issue(request map[string]any) {
	command, err := decodeCommand(request)
	if err != nil {
		d.t.Fatal(err)
	}
	d.call++
	command.Call = d.call
	// The query TypeScript makes during the command is a fact the Go command
	// carries.
	if command.Kind == ApplyOnQuit {
		command.Eligibility = Eligible
		if answer, ok := d.next(eligibilityQuery); ok && d.eligibility {
			command.Eligibility = RequiresRelaunch
			if _, thrown := answer.(map[string]any); thrown {
				command.Eligibility = Unconfirmed
			}
		}
	}
	d.apply(command)
}

func (d *driver) apply(input Input) {
	state, out := Reduce(d.state, Clock{Milliseconds: d.now, Read: !d.unreadable}, input)
	if out.Rejection != Applied {
		d.t.Fatalf("rejected %d: %#v", out.Rejection, input)
	}
	d.state = state
	for _, completion := range out.Completed {
		d.done = append(d.done, renderCompletion(completion))
	}
	for _, effect := range out.Effects {
		d.perform(effect)
	}
}

func (d *driver) perform(effect Effect) {
	d.calls = append(d.calls, renderCall(effect))
	if effect.Kind == CancelPending {
		return
	}
	value, scripted := d.next(string(effect.Kind))
	if effect.ID == 0 {
		return
	}
	if effect.Kind == Transfer {
		d.lastDownload = effect.ID
	}
	switch {
	case scripted:
		d.queue(effect.Kind, effect.ID, value)
	case effect.Kind == Publish:
		d.queued = append(d.queued, Reply{effect.ID, Done{}})
	default:
		d.held[effect.Kind] = append(d.held[effect.Kind], effect.ID)
	}
}

func (d *driver) queue(port EffectKind, effect uint64, value any) {
	answer, err := decodeAnswer(port, value)
	if err != nil {
		d.t.Fatal(err)
	}
	d.queued = append(d.queued, Reply{effect, answer})
}

func (d *driver) drainReplies() {
	for len(d.queued) > 0 {
		reply := d.queued[0]
		d.queued = d.queued[1:]
		d.apply(reply)
	}
}

var stepFields = []string{
	"do", "manual", "version", "action", "key", "enabled", "scope", "request", "expectedBuildId",
	"answer", "with", "progress", "at", "clock", "reply", "calls", "view", "done", "handoffSafe", "quit",
}

func (d *driver) step(step map[string]any, label string) {
	t := d.t
	for name := range step {
		if !slices.Contains(stepFields, name) {
			t.Fatalf("%s: unknown field %s", label, name)
		}
	}
	d.calls, d.done, d.replies = []any{}, []any{}, map[string][]any{}
	if replies, ok := step["reply"].(map[string]any); ok {
		for port, list := range replies {
			d.replies[port] = slices.Clone(list.([]any))
		}
	}
	if at, ok := step["at"].(float64); ok {
		d.now = int64(at)
	}
	d.unreadable = step["clock"] == "unreadable"
	switch {
	case step["do"] != nil:
		request := map[string]any{}
		for _, name := range stepFields[:9] {
			if value, ok := step[name]; ok {
				request[name] = value
			}
		}
		d.issue(request)
	case step["answer"] != nil:
		port := EffectKind(step["answer"].(string))
		if len(d.held[port]) == 0 {
			t.Fatalf("%s: unanswered %s", label, port)
		}
		id := d.held[port][0]
		d.held[port] = d.held[port][1:]
		d.queue(port, id, step["with"])
	case step["progress"] != nil:
		if d.lastDownload == 0 {
			t.Fatalf("%s: no download call", label)
		}
		r := open(step["progress"])
		report := Report{d.lastDownload, Progress{
			Stage: Stage(field[string](r, "stage")), ReceivedBytes: r.integer("receivedBytes"), TotalBytes: r.integer("totalBytes"),
		}}
		if err := r.close(); err != nil {
			if !d.fractional {
				t.Fatalf("%s: %v", label, err)
			}
			d.dropped++
			break
		}
		state, out := Reduce(d.state, Clock{Milliseconds: d.now, Read: !d.unreadable}, report)
		// A report of an answered download is not outstanding and changes nothing.
		if out.Rejection == Applied {
			d.state = state
			for _, effect := range out.Effects {
				d.perform(effect)
			}
		}
	}
	d.drainReplies()

	expected := []any{}
	for _, call := range step["calls"].([]any) {
		if call.([]any)[0] != eligibilityQuery {
			expected = append(expected, call)
		}
	}
	if got, want := canonical(t, d.calls), canonical(t, expected); got != want {
		t.Fatalf("%s: calls\n got %s\nwant %s", label, got, want)
	}
	if got, want := canonical(t, renderView(d.state.View())), canonical(t, step["view"]); got != want {
		t.Fatalf("%s: view\n got %s\nwant %s", label, got, want)
	}
	sorted := func(list any) []string {
		entries, _ := list.([]any)
		out := []string{}
		for _, entry := range entries {
			out = append(out, canonical(t, entry))
		}
		sort.Strings(out)
		return out
	}
	if got, want := sorted(d.done), sorted(step["done"]); !slices.Equal(got, want) {
		t.Fatalf("%s: done\n got %v\nwant %v", label, got, want)
	}
	if safe, ok := step["handoffSafe"].(bool); ok && d.state.HandoffSafe() != safe {
		t.Fatalf("%s: handoffSafe %v", label, !safe)
	}
	if quit, ok := step["quit"]; ok {
		if got, want := canonical(t, renderQuit(d.state.Quit())), canonical(t, quit); got != want {
			t.Fatalf("%s: quit\n got %s\nwant %s", label, got, want)
		}
	}
	for port, left := range d.replies {
		if len(left) != 0 {
			t.Fatalf("%s: unused replies of %s", label, port)
		}
	}
}

// decodes reports whether every value a row passes in fits the Go types.
func (loaded table) decodes(t *testing.T, row scenario) error {
	var failure error
	note := func(err error) {
		if failure == nil {
			failure = err
		}
	}
	for _, raw := range row.Steps {
		step := loaded.resolve(t, raw).(map[string]any)
		if step["do"] != nil {
			request := map[string]any{}
			for _, name := range stepFields[:9] {
				if value, ok := step[name]; ok {
					request[name] = value
				}
			}
			_, err := decodeCommand(request)
			note(err)
		}
		if port, ok := step["answer"].(string); ok {
			_, err := decodeAnswer(EffectKind(port), step["with"])
			note(err)
		}
		replies, _ := step["reply"].(map[string]any)
		for port, list := range replies {
			if port == eligibilityQuery {
				continue
			}
			for _, value := range list.([]any) {
				if fields, ok := value.(map[string]any); ok && fields["during"] != nil {
					value = fields["then"]
					if port == string(Publish) {
						value = nil
					}
				}
				_, err := decodeAnswer(EffectKind(port), value)
				note(err)
			}
		}
	}
	return failure
}

func TestScenarioTable(t *testing.T) {
	loaded := loadTable(t)
	named := map[string]bool{}
	replayed, differing, decoder := 0, 0, 0
	for _, row := range loaded.Cases {
		if named[row.Name] {
			t.Fatalf("row named twice: %s", row.Name)
		}
		named[row.Name] = true
		if slices.Contains(decoderRows, row.Name) {
			decoder++
			// A row that fits the Go types has to be replayed.
			if loaded.decodes(t, row) == nil {
				t.Errorf("listed as decoder but expressible: %s", row.Name)
			}
			continue
		}
		steps := row.Steps
		if changed, ok := differences[row.Name]; ok {
			differing++
			var replaced []map[string]any
			if err := json.Unmarshal([]byte(changed.steps), &replaced); err != nil {
				t.Fatalf("%s: %v", row.Name, err)
			}
			if changed.reason == "" || reflect.DeepEqual(loaded.resolve(t, toList(replaced)), loaded.resolve(t, toList(steps))) {
				t.Errorf("%s: a difference needs a reason and another answer", row.Name)
			}
			steps = replaced
		} else {
			replayed++
		}
		t.Run(row.Name, func(t *testing.T) {
			ports, given := row.Ports, loaded.Givens[row.Given]
			if row.Given != "" {
				if given.Steps == nil || row.Ports != nil {
					t.Fatalf("given %q", row.Given)
				}
				ports = given.Ports
			}
			d := newDriver(t, ports)
			d.fractional = slices.Contains(fractionalReports, row.Name)
			defer func() {
				if d.fractional && d.dropped != 1 && !t.Failed() {
					t.Errorf("listed for a fractional report but dropped %d", d.dropped)
				}
			}()
			for index, step := range given.Steps {
				d.step(loaded.resolve(t, step).(map[string]any), fmt.Sprintf("given %s step %d", row.Given, index))
			}
			for index, step := range steps {
				d.step(loaded.resolve(t, step).(map[string]any), fmt.Sprintf("step %d", index))
			}
		})
	}
	for _, name := range decoderRows {
		if !named[name] {
			t.Errorf("decoder row does not exist: %s", name)
		}
	}
	for name := range differences {
		if !named[name] || slices.Contains(decoderRows, name) {
			t.Errorf("differing row does not exist or is skipped: %s", name)
		}
	}
	for _, name := range fractionalReports {
		if !named[name] || slices.Contains(decoderRows, name) {
			t.Errorf("fractional row does not exist or is skipped: %s", name)
		}
	}
	if replayed+differing+decoder != len(loaded.Cases) {
		t.Errorf("rows unaccounted: %d+%d+%d of %d", replayed, differing, decoder, len(loaded.Cases))
	}
	t.Logf("rows: %d replayed as written, %d differing, %d decoder, %d total", replayed, differing, decoder, len(loaded.Cases))
}

func toList(steps []map[string]any) []any {
	out := make([]any, len(steps))
	for index := range steps {
		out[index] = steps[index]
	}
	return out
}

func TestScenarioTableCodes(t *testing.T) {
	loaded := loadTable(t)
	if RecheckMilliseconds != loaded.Constants.RecheckMs {
		t.Fatalf("recheck interval %d", RecheckMilliseconds)
	}
	if !slices.Equal(recheckable, loaded.Codes.Recheckable) || !slices.Equal(confirmedOnly, loaded.Codes.ConfirmedOnly) {
		t.Fatalf("lists %v %v", recheckable, confirmedOnly)
	}
	for _, code := range loaded.Codes.Final {
		if retryable(code) {
			t.Errorf("final code is retryable: %s", code)
		}
	}
	for _, code := range loaded.Codes.Unresolved {
		if !Unresolved(code) {
			t.Errorf("unresolved code is resolved: %s", code)
		}
	}
	for _, code := range unresolvedStages {
		if !slices.Contains(loaded.Codes.Unresolved, code) {
			t.Errorf("stage code missing from the table: %s", code)
		}
	}
}
