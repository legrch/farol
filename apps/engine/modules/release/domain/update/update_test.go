package update_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	service "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	. "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// The replay of the language-neutral scenario table shared with the TypeScript
// updater. What a row means is stated in its `about`. Ports only: the Go
// machine replaces the calls with effects and the answers with replies. It runs
// twice, against the rules and against the service around them.

const scenarioTable = "../../../../../../tests/fixtures/release-updater-cases.json"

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
		  "calls":[["publish","$view.downloading"],["download","aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"],["publish","$view.failed/UPDATE_STAGING_OUTCOME_UNKNOWN/fenced"]],
		  "view":"$view.failed/UPDATE_STAGING_OUTCOME_UNKNOWN/fenced","done":[["download"]]},
		 {"do":"check","manual":true,"calls":[],"view":"$view.failed/UPDATE_STAGING_OUTCOME_UNKNOWN/fenced","done":[["check"]]},
		 {"do":"download","calls":[],"view":"$view.failed/UPDATE_STAGING_OUTCOME_UNKNOWN/fenced","done":[["download"]]}]`,
	},
	"download: pinned: an UNKNOWN retention code without the flag is not fenced": {
		reason: "a retention that may have been committed is never repeated",
		steps: `[
		 {"do":"download","reply":{"download":["$download.a"],"retain":[{"ok":false,"code":"UPDATE_READY_COMMIT_UNKNOWN"}]},
		  "calls":[["publish","$view.downloading"],["download","aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"],["retain","$update.a"],["publish",{"phase":"failed","code":"UPDATE_READY_COMMIT_UNKNOWN","recoveryRequired":true}]],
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
	case Apply, ApplyQuitting:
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
		if port == Discover || port == Transfer || port == Import {
			refused.RetryAt = r.integer("retryAt")
		}
		return refused, r.close()
	}
	switch port {
	case RecoverRetained:
		out := Restored{}
		if update := field[map[string]any](r, "update"); update != nil {
			staged, err := decodePackage(update)
			if err != nil {
				return nil, err
			}
			out.Retained, out.Package = true, staged
		}
		return out, r.close()
	case Discover:
		out := Found{DeclinedBuildID: field[string](r, "declinedBuildId")}
		if release := field[map[string]any](r, "release"); release != nil {
			inner := open(release)
			out.Available, out.Version = true, field[string](inner, "version")
			out.BuildID, out.Notes = field[string](inner, "buildId"), field[string](inner, "notes")
			if err := inner.close(); err != nil {
				return nil, err
			}
		}
		if choices := field[map[string]any](r, "choices"); choices != nil {
			inner := open(choices)
			out.Choices = Choices{true, field[string](inner, "skippedVersion"), field[string](inner, "deferredVersion")}
			if err := inner.close(); err != nil {
				return nil, err
			}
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
		optional("blockedBy", view.BlockedBy)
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
		if view.InstallsByItself {
			out["installsByItself"] = true
		}
		optional("notes", view.Notes)
	case Applying:
		out["version"] = view.Version
	case Failed:
		out["code"], out["recoveryRequired"] = view.Code, view.RecoveryRequired
		if view.RetryAt != 0 {
			out["retryAt"] = view.RetryAt
		}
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
	case Transfer, SkipBuild, DeferBuild:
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

// --- the driver that stands for the desktop ---

// machine is what a row drives: the rules themselves, or the service around
// them with a scripted desktop.
type machine interface {
	apply(Clock, Input) Output
	observe() (View, QuitState, bool)
}

type pure struct{ state State }

func (p *pure) apply(now Clock, input Input) Output {
	state, out := Reduce(p.state, now, input)
	p.state = state
	return out
}

func (p *pure) observe() (View, QuitState, bool) {
	return p.state.View(), p.state.Quit(), p.state.HandoffSafe()
}

type driver struct {
	t            *testing.T
	machine      machine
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

func newDriver(t *testing.T, names []string, build func(*testing.T, Ports) machine) *driver {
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
	d.machine = build(t, ports)
	return d
}

func (d *driver) clock() Clock { return Clock{Milliseconds: d.now, Read: !d.unreadable} }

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
	out := d.machine.apply(d.clock(), input)
	if out.Rejection != Applied {
		d.t.Fatalf("rejected %d: %#v", out.Rejection, input)
	}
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
		out := d.machine.apply(d.clock(), report)
		// A report of an answered download is not outstanding and changes nothing.
		if out.Rejection == Applied {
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
	view, state, quiet := d.machine.observe()
	if got, want := canonical(t, renderView(view)), canonical(t, step["view"]); got != want {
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
	if safe, ok := step["handoffSafe"].(bool); ok && quiet != safe {
		t.Fatalf("%s: handoffSafe %v", label, !safe)
	}
	if quit, ok := step["quit"]; ok {
		if got, want := canonical(t, renderQuit(state)), canonical(t, quit); got != want {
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
	replay(t, func(_ *testing.T, ports Ports) machine { return &pure{New(ports)} })
}

func TestScenarioTableThroughTheService(t *testing.T) {
	replay(t, newServiceMachine)
}

func replay(t *testing.T, build func(*testing.T, Ports) machine) {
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
			d := newDriver(t, ports, build)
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

// --- the service with a scripted desktop ---

const patience = 10 * time.Second

// asked is a context that ends when somebody waits for it: a caller that is
// known to wait, and a poll that takes only what is already there.
type asked struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
	gave    func() error
}

func ask(gave func() error) *asked {
	return &asked{Context: context.Background(), waiting: make(chan struct{}), gave: gave}
}

func (a *asked) Done() <-chan struct{} {
	a.once.Do(func() { close(a.waiting) })
	if a.gave() == nil {
		return nil
	}
	return a.waiting
}

func (a *asked) Err() error {
	select {
	case <-a.waiting:
		return a.gave()
	default:
		return nil
	}
}

type scriptClock struct {
	mu  sync.Mutex
	now Clock
}

func (c *scriptClock) set(now Clock) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

func (c *scriptClock) Milliseconds() (int64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now.Milliseconds, c.now.Read
}

type scriptTimer struct {
	fired   chan time.Time
	stopped chan struct{}
}

type scriptTimers struct {
	mu   sync.Mutex
	made []scriptTimer
}

func (s *scriptTimers) Timer(time.Duration) (<-chan time.Time, func() bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	timer := scriptTimer{make(chan time.Time), make(chan struct{})}
	s.made = append(s.made, timer)
	return timer.fired, func() bool { close(timer.stopped); return true }
}

func (s *scriptTimers) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.made)
}

type serviceMachine struct {
	t       *testing.T
	service *service.Service
	clock   *scriptClock
	timers  *scriptTimers
	// bounds are the timers armed for taken effects.
	bounds            map[uint64]scriptTimer
	handed            map[uint64]EffectKind
	started, finished int
	completions       chan Completion
}

// kept is a launcher that can keep a helper.
type kept struct{}

func (kept) Available() bool { return true }

func newServiceMachine(t *testing.T, ports Ports) machine {
	clock, timers := &scriptClock{}, &scriptTimers{}
	return &serviceMachine{
		t: t, clock: clock, timers: timers,
		service:     service.New(ports, clock, timers, &sync.Mutex{}, kept{}),
		bounds:      map[uint64]scriptTimer{},
		handed:      map[uint64]EffectKind{},
		completions: make(chan Completion, 64),
	}
}

func (m *serviceMachine) status() *service.StatusResult {
	status, err := m.service.Status(context.Background(), service.StatusQuery{})
	if err != nil {
		m.t.Fatal(err)
	}
	return status
}

func (m *serviceMachine) observe() (View, QuitState, bool) {
	status := m.status()
	return status.View, status.Quit, status.HandoffSafe
}

func (m *serviceMachine) apply(now Clock, input Input) Output {
	m.clock.set(now)
	var out Output
	switch value := input.(type) {
	case Command:
		m.command(value)
	case Reply:
		out.Rejection = m.answer(value)
	case Report:
		result, err := m.service.Progress(context.Background(), service.ProgressCommand{Effect: value.Effect, Progress: value.Progress})
		if err != nil {
			m.t.Fatal(err)
		}
		out.Rejection = result.Rejection
	}
	// Everything the input completed has left the pending callers by now.
	for want := m.started - m.status().Pending; m.finished < want; m.finished++ {
		select {
		case completion := <-m.completions:
			out.Completed = append(out.Completed, completion)
		case <-time.After(patience):
			m.t.Fatal("a completed command did not return")
		}
	}
	out.Effects = m.take()
	return out
}

// answer lets the bound of the service expire an effect, as a desktop cannot.
func (m *serviceMachine) answer(reply Reply) Rejection {
	if _, expired := reply.Answer.(Expired); expired {
		timer, ok := m.bounds[reply.Effect]
		if !ok {
			m.t.Fatalf("no bound for effect %d", reply.Effect)
		}
		for _, signal := range []func() bool{
			func() bool {
				select {
				case timer.fired <- time.Time{}:
					return true
				case <-time.After(patience):
					return false
				}
			},
			func() bool {
				select {
				case <-timer.stopped:
					return true
				case <-time.After(patience):
					return false
				}
			},
		} {
			if !signal() {
				m.t.Fatalf("effect %d did not expire", reply.Effect)
			}
		}
		return Applied
	}
	result, err := m.service.Answer(context.Background(), service.AnswerCommand{Effect: reply.Effect, Kind: m.handed[reply.Effect], Answer: reply.Answer})
	if err != nil {
		m.t.Fatal(err)
	}
	return result.Rejection
}

func (m *serviceMachine) take() []Effect {
	var taken []Effect
	for {
		made := m.timers.count()
		next, err := m.service.Next(ask(func() error { return context.Canceled }), service.NextCommand{})
		if errors.Is(err, context.Canceled) || errors.Is(err, service.ErrClosed) {
			return taken
		}
		if err != nil {
			m.t.Fatal(err)
		}
		if id := next.Effect.ID; id != 0 {
			if m.handed[id] != "" {
				m.t.Fatalf("effect %d handed out twice", id)
			}
			m.handed[id] = next.Effect.Kind
		}
		if m.timers.count() > made {
			m.bounds[next.Effect.ID] = m.timers.made[made]
		}
		taken = append(taken, next.Effect)
	}
}

// command calls the service and returns once the command is applied: its caller
// then waits or has its completion.
func (m *serviceMachine) command(command Command) {
	ctx, returned := ask(func() error { return nil }), make(chan struct{})
	m.started++
	go func() {
		defer close(returned)
		m.completions <- m.call(ctx, command)
	}()
	select {
	case <-ctx.waiting:
	case <-returned:
	case <-time.After(patience):
		m.t.Fatal("command not applied")
	}
}

func (m *serviceMachine) call(ctx context.Context, command Command) Completion {
	out := Completion{Command: command.Kind}
	s := m.service
	var err error
	switch command.Kind {
	case Initialize:
		_, err = s.Initialize(ctx, service.InitializeCommand{})
	case Check:
		_, err = s.Check(ctx, service.CheckCommand{Manual: command.Manual})
	case ManualCheck:
		_, err = s.ManualCheck(ctx, service.ManualCheckCommand{})
	case ScheduledCheck:
		_, err = s.ScheduledCheck(ctx, service.ScheduledCheckCommand{})
	case Download:
		_, err = s.Download(ctx, service.DownloadCommand{})
	case Skip:
		_, err = s.Skip(ctx, service.SkipCommand{})
	case Later:
		_, err = s.Later(ctx, service.LaterCommand{})
	case Restart:
		_, err = s.Restart(ctx, service.RestartCommand{})
	case ConfirmRestart:
		_, err = s.ConfirmRestart(ctx, service.ConfirmRestartCommand{Version: command.Version})
	case PrepareLocal:
		_, err = s.PrepareLocal(ctx, service.PrepareLocalCommand{Replacing: command.Replacing, BuildID: command.BuildID})
	case Close:
		_, err = s.Close(ctx, service.CloseCommand{})
	case Acknowledge:
		_, err = s.Acknowledge(ctx, service.AcknowledgeCommand{Key: command.Key})
	case ApplyOnQuit:
		var result *service.ApplyOnQuitResult
		result, err = s.ApplyOnQuit(ctx, service.ApplyOnQuitCommand{Request: command.Request, Eligibility: command.Eligibility})
		if err == nil {
			out.Receipt = result.Receipt
		}
	case SetAutomatic:
		var result *service.SetAutomaticResult
		result, err = s.SetAutomatic(ctx, service.SetAutomaticCommand{Enabled: command.Enabled, Scope: command.Scope})
		if err == nil {
			out.Written = result.Preference
		}
	case SetOnQuit:
		var result *service.SetOnQuitResult
		result, err = s.SetOnQuit(ctx, service.SetOnQuitCommand{Enabled: command.Enabled})
		if err == nil {
			out.Written = result.Preference
		}
	default:
		err = fmt.Errorf("no method for %s", command.Kind)
	}
	switch {
	case errors.Is(err, service.ErrUnconfirmed):
		out.Failed, out.Code = true, "UPDATE_NOTICE_OUTCOME_UNKNOWN"
	case errors.Is(err, service.ErrFailed):
		out.Failed = true
	case err != nil:
		m.t.Error(err)
	}
	return out
}
