package update

import (
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"math"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

var shapes = []string{
	`{"result":"done"}`,
	`{"result":"lost"}`,
	`{"result":"refused","code":"UPDATE_OFFLINE","recovery":"not-required"}`,
	`{"result":"restored","restored":{}}`,
	`{"result":"found","found":{"available":false,"choices":{"read":true}}}`,
	`{"result":"staged","package":{"handle":"h","version":"2.0.0","buildId":"` + buildA + `","archiveSha256":"` + digest + `","artifactSha256":"` + digest + `"}}`,
	`{"result":"accepted"}`,
	`{"result":"notice","notice":{"key":"k","seen":false}}`,
	`{"result":"confirmed","enabled":true}`,
}

// Each kind admits its own results and lost, and nothing of another shape.
func TestEveryKindHasItsOwnClosedAnswer(t *testing.T) {
	admitted := map[rules.EffectKind][]int{
		rules.Publish: {0, 1}, rules.Retain: {0, 1, 2}, rules.SkipBuild: {0, 1, 2}, rules.DeferBuild: {0, 1, 2},
		rules.MarkSeen: {0, 1, 2}, rules.ResolveFailure: {0, 1, 2},
		rules.RecoverRetained: {1, 2, 3}, rules.Discover: {1, 2, 4}, rules.Transfer: {1, 2, 5}, rules.Import: {1, 2, 5},
		rules.Apply: {1, 6}, rules.ApplyQuitting: {1, 6},
		rules.DescribeNotice: {1, 7}, rules.ReadAutomatic: {1, 8}, rules.ReadQuitPreference: {1, 8},
		rules.WriteAutomatic: {1, 8}, rules.WriteQuitPreference: {1, 8},
	}
	for kind, allowed := range admitted {
		for index, body := range shapes {
			answer, ok := decodeAnswer(kind, json.RawMessage(body))
			if ok != slices.Contains(allowed, index) {
				t.Errorf("%s %s: admitted %v", kind, body, ok)
			}
			if _, expired := answer.(rules.Expired); expired {
				t.Errorf("%s %s: expired", kind, body)
			}
			var fields map[string]any
			if err := json.Unmarshal([]byte(body), &fields); err != nil {
				t.Fatal(err)
			}
			fields["extra"] = true
			widened, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := decodeAnswer(kind, widened); ok {
				t.Errorf("%s admits an unknown field: %s", kind, widened)
			}
		}
		for _, body := range []string{``, `null`, `[]`, `{}`, `{"result":"expired"}`, `{"result":"lost","result":"lost"}`} {
			if _, ok := decodeAnswer(kind, json.RawMessage(body)); ok {
				t.Errorf("%s admits %s", kind, body)
			}
		}
	}
	if _, ok := decodeAnswer(rules.CancelPending, json.RawMessage(shapes[1])); ok {
		t.Error("a notification was answered")
	}
}

func TestARecoveredPackageMaySayWhyItIsStillHere(t *testing.T) {
	body := func(rest string) json.RawMessage {
		return json.RawMessage(`{"result":"restored","restored":{` + rest + `}}`)
	}
	pack := `"package":{"handle":"h","version":"2.0.0","buildId":"` + buildA + `","archiveSha256":"` + digest + `","artifactSha256":"` + digest + `"}`
	answer, ok := decodeAnswer(rules.RecoverRetained, body(pack+`,"blockedBy":"UPDATE_HELPER_NOT_STARTED"`))
	if restored, is := answer.(rules.Restored); !ok || !is || !restored.Retained || restored.BlockedBy != "UPDATE_HELPER_NOT_STARTED" {
		t.Errorf("%+v %v", answer, ok)
	}
	for _, rest := range []string{`"blockedBy":"UPDATE_HELPER_NOT_STARTED"`, pack + `,"blockedBy":"UPDATE_NOBODY_KNOWS"`} {
		if _, ok := decodeAnswer(rules.RecoverRetained, body(rest)); ok {
			t.Errorf("admitted %s", rest)
		}
	}
}

func TestAnswersWithTheFieldsOfAnotherResultAreRefused(t *testing.T) {
	refused := map[rules.EffectKind][]string{
		rules.Publish:         {`{"result":"done","code":"X"}`},
		rules.Retain:          {`{"result":"done","code":"UPDATE_OFFLINE"}`, `{"result":"lost","recovery":"required"}`, `{"result":"refused","code":"UPDATE_OFFLINE"}`, `{"result":"refused","recovery":"required"}`, `{"result":"refused","code":"UPDATE_OFFLINE","recovery":"unstated","retryAt":"1900000600000"}`},
		rules.RecoverRetained: {`{"result":"restored"}`, `{"result":"restored","restored":{},"code":"X"}`, `{"result":"lost","restored":{}}`, `{"result":"refused","code":"UPDATE_OFFLINE","recovery":"unstated","restored":{}}`},
		rules.Discover: {
			`{"result":"found"}`, `{"result":"lost","found":{"available":false,"choices":{"read":true}}}`, `{"result":"found","found":{"available":false}}`,
			`{"result":"found","found":{"available":true,"choices":{"read":true}}}`,
			`{"result":"found","found":{"available":true,"version":"2.0.0","choices":{"read":true}}}`,
			`{"result":"found","found":{"available":false,"version":"2.0.0","choices":{"read":true}}}`,
			`{"result":"found","found":{"available":false,"notes":"n","choices":{"read":true}}}`,
			`{"result":"found","found":{"available":false,"choices":{"read":false,"skippedVersion":"2.0.0"}}}`,
			`{"result":"found","found":{"available":false,"choices":{"read":false,"deferredVersion":"2.0.0"}}}`,
			`{"result":"found","found":{"available":false,"choices":{"read":true}},"retryAt":"1900000600000"}`, `{"result":"lost","retryAt":"1900000600000"}`,
			`{"result":"refused","code":"UPDATE_OFFLINE","recovery":"unstated","retryAt":1900000600000}`,
		},
		rules.Transfer:       {`{"result":"staged"}`, `{"result":"staged","package":{"handle":"h"}}`, `{"result":"lost","code":"X"}`, `{"result":"lost","retryAt":"1900000600000"}`},
		rules.Apply:          {`{"result":"accepted","code":"UPDATE_OFFLINE"}`, `{"result":"blocked"}`, `{"result":"unknown"}`, `{"result":"lost","code":"UPDATE_OFFLINE"}`},
		rules.DescribeNotice: {`{"result":"notice"}`, `{"result":"lost","notice":{"key":"k","seen":true}}`},
		rules.ReadAutomatic:  {`{"result":"confirmed"}`, `{"result":"confirmed","enabled":true,"code":"UPDATE_OFFLINE"}`, `{"result":"blocked"}`, `{"result":"refused","code":"UPDATE_WRITE_REFUSED"}`},
		rules.WriteAutomatic: {`{"result":"blocked","code":"UPDATE_PREFERENCES_UNREADABLE"}`, `{"result":"unknown"}`, `{"result":"lost","enabled":false}`},
		rules.SkipBuild:      {`{"result":"restored"}`},
		rules.ResolveFailure: {`{"result":"accepted"}`},
	}
	for kind, bodies := range refused {
		for _, body := range bodies {
			if answer, ok := decodeAnswer(kind, json.RawMessage(body)); ok {
				t.Errorf("%s admits %s as %#v", kind, body, answer)
			}
		}
	}
}

// The facts of a search reach the rules as they are; nothing is decided here.
func TestAFoundReleaseBringsItsFacts(t *testing.T) {
	for body, want := range map[string]rules.Found{
		`{"available":false,"choices":{"read":false}}`: {},
		`{"available":false,"declinedBuildId":"` + buildA + `","choices":{"read":true}}`: {
			DeclinedBuildID: buildA, Choices: rules.Choices{Read: true},
		},
		`{"available":true,"version":"2.0.0","buildId":"` + buildA + `","notes":"n","choices":{"read":true,"skippedVersion":"2.0.0","deferredVersion":"1.0.0"}}`: {
			Available: true, Version: "2.0.0", BuildID: buildA, Notes: "n",
			Choices: rules.Choices{Read: true, SkippedVersion: "2.0.0", DeferredVersion: "1.0.0"},
		},
	} {
		answer, ok := decodeAnswer(rules.Discover, json.RawMessage(`{"result":"found","found":`+body+`}`))
		if !ok || answer != want {
			t.Errorf("%s: %#v %v", body, answer, ok)
		}
	}
}

// A refused search or download may say when to ask again.
func TestARefusalMayNameItsEnd(t *testing.T) {
	for _, kind := range []rules.EffectKind{rules.Discover, rules.Transfer, rules.Import} {
		answer, ok := decodeAnswer(kind, json.RawMessage(`{"result":"refused","code":"UPDATE_OFFLINE","recovery":"unstated","retryAt":"1900000600000"}`))
		if !ok || answer != (rules.Refused{Code: "UPDATE_OFFLINE", Recovery: rules.Unstated, RetryAt: 1_900_000_600_000}) {
			t.Errorf("%s: %#v %v", kind, answer, ok)
		}
		// Beyond what a host number holds exactly there is no such time.
		if _, ok := decodeAnswer(kind, json.RawMessage(`{"result":"refused","code":"UPDATE_OFFLINE","recovery":"unstated","retryAt":"9007199254740992"}`)); ok {
			t.Errorf("%s admits a time no clock reaches", kind)
		}
	}
}

// A code outside the closed list is never a refusal, a block or a known result.
func TestAnUnknownCodeIsLost(t *testing.T) {
	for _, code := range []string{"UPDATE_SOMETHING_NEW", "bad-code", "not a code", "", "update_offline"} {
		for kind, body := range map[rules.EffectKind]string{
			rules.Retain:          `{"result":"refused","code":%q,"recovery":"not-required"}`,
			rules.RecoverRetained: `{"result":"refused","code":%q,"recovery":"not-required"}`,
			rules.Discover:        `{"result":"refused","code":%q,"recovery":"not-required"}`,
			rules.Transfer:        `{"result":"refused","code":%q,"recovery":"not-required"}`,
			rules.Apply:           `{"result":"blocked","code":%q}`,
			rules.ApplyQuitting:   `{"result":"unknown","code":%q}`,
			rules.DescribeNotice:  `{"result":"notice","notice":{"key":"k","seen":false,"blockedBy":%q}}`,
			rules.ReadAutomatic:   `{"result":"blocked","code":%q}`,
			rules.WriteAutomatic:  `{"result":"refused","code":%q}`,
		} {
			answer, ok := decodeAnswer(kind, json.RawMessage(fmt.Sprintf(body, code)))
			if _, lost := answer.(rules.Lost); !ok || !lost {
				t.Errorf("%s %q: %#v %v", kind, code, answer, ok)
			}
		}
	}
	answer, _ := decodeAnswer(rules.Retain, json.RawMessage(`{"result":"refused","code":"UPDATE_WORK_PENDING","recovery":"required"}`))
	if answer != (rules.Refused{Code: "UPDATE_WORK_PENDING", Recovery: rules.Required}) {
		t.Errorf("a listed refusal: %#v", answer)
	}
}

// The scenario table shared with the TypeScript updater, replayed through the
// methods with a scripted desktop. The domain replays it against the rules and
// the service; here a row also has to survive the wire in both directions.

const scenarioTable = "../../../../../../tests/fixtures/release-updater-cases.json"

type scenario struct {
	Name  string           `json:"name"`
	Given string           `json:"given"`
	Ports []string         `json:"ports"`
	Steps []map[string]any `json:"steps"`
}

type table struct {
	Schema string              `json:"schema"`
	Values map[string]any      `json:"values"`
	Givens map[string]scenario `json:"givens"`
	Cases  []scenario          `json:"cases"`
	Codes  map[string][]string `json:"codes"`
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
	switch node := node.(type) {
	case string:
		name, found := strings.CutPrefix(node, "$")
		if !found {
			return node
		}
		entry, ok := loaded.Values[name]
		if !ok {
			t.Fatalf("no value %s", node)
		}
		return loaded.resolve(t, entry)
	case []any:
		out := make([]any, len(node))
		for index := range node {
			out[index] = loaded.resolve(t, node[index])
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for key, entry := range node {
			out[key] = loaded.resolve(t, entry)
		}
		return out
	}
	return node
}

// unwired are the rows the closed wire cannot answer as written. The domain
// replay holds all of them.
var unwired = map[string]string{
	"refused: every command that fresh does not admit": unopened,
	"close: from fresh":                                                               unopened,
	"quit: from fresh without quit consent ports":                                     unopened,
	"golden: fresh and its owner handoff answer":                                      unopened,
	"initialize: close before initialize keeps recovery unrun":                        unopened,
	"automatic: is unloaded before initialize":                                        unopened,
	"quit preference: is unloaded before initialize":                                  unopened,
	"automatic: rejects an invalid value or scope":                                    unshaped,
	"quit preference: rejects a value that is not a boolean":                          unshaped,
	"quit: a request of another shape claims nothing":                                 unshaped,
	"quit preference: a legacy boolean is not consent":                                unreported,
	"quit preference: a record with an extra field is not consent":                    unreported,
	"quit preference: nothing is not consent":                                         unreported,
	"quit preference: an echo with an extra field is unknown and never rewritten":     unreported,
	"quit preference: a refusal with a malformed code is unknown and never rewritten": unreported,
}

const (
	// Nothing runs before open, and open initializes: there is no such lifetime.
	unopened = "a command or a view before initialize"
	// The method refuses the request where the controller took and ignored it.
	unshaped = "a command of no admitted shape"
	// The desktop cannot say what it saw and reports lost, which keeps the same
	// fence under the code of a lost answer.
	unreported = "an answer of no admitted shape"
)

// changed are the rows of the domain's difference list: the domain replay holds
// the answers Go gives instead, so they are not held here a second time.
var changed = []string{
	"check: pinned: an UNKNOWN discovery code without the flag is not fenced",
	"download: pinned: an UNKNOWN download code without the flag is not fenced",
	"download: pinned: an UNKNOWN retention code without the flag is not fenced",
	"handoff: pinned: an unrecognized restart status stays applying",
}

var portFields = map[string]string{
	string(rules.ReadAutomatic): "readAutomatic", string(rules.WriteAutomatic): "writeAutomatic",
	string(rules.ReadQuitPreference): "readOnQuit", string(rules.WriteQuitPreference): "writeOnQuit",
	string(rules.DescribeNotice): "notice", string(rules.MarkSeen): "noticeSeen",
	string(rules.ResolveFailure): "failureResolved", string(rules.Import): "prepareLocal",
	string(rules.ApplyQuitting): "applyOnQuit",
}

const eligibilityQuery = "canInstallOnNormalQuit"

var methodNames = map[string]string{
	"initialize": "open", "check": "check", "manualCheck": "manual", "scheduledCheck": "scheduled",
	"download": "download", "skip": "skip", "later": "later", "restart": "restart", "restartConfirmed": "confirm",
	"prepareLocal": "prepare", "close": "close", "acknowledgeNotice": "acknowledge",
	"setAutomaticUpdatePreference": "automatic", "setInstallOnQuitPreference": "onquit", "applyOnNormalQuit": "quit",
}

type completion struct {
	command string
	outcome envelope.Outcome
}

type replay struct {
	f           *fixture
	ports       map[string]any
	eligibility bool
	replies     map[string][]any
	held        map[string][]wire.ReleaseUpdateEffect
	bounds      map[string]chan time.Time
	download    string
	calls, done []any
	completed   chan completion
	// tape is set while the exchange of a row is being recorded.
	tape *tape
}

func (r *replay) next(port string) (any, bool) {
	if len(r.replies[port]) == 0 {
		return nil, false
	}
	answer := r.replies[port][0]
	r.replies[port] = r.replies[port][1:]
	if fields, ok := answer.(map[string]any); ok && fields["during"] != nil {
		r.issue(fields["during"].(map[string]any))
		return fields["then"], true
	}
	return answer, true
}

// issue sends one command as its method and returns once it waits or answered.
func (r *replay) issue(step map[string]any) {
	name, body := r.command(step)
	if r.tape != nil && !r.tape.send(r, step, name, body) {
		return
	}
	request := r.f.request("release.update."+name, body)
	go func() {
		r.completed <- completion{fmt.Sprint(step["do"]), r.f.serve("release.update."+name, request)}
	}()
	synctest.Wait()
	r.observe()
}

// command is the method and the body of one scripted command.
func (r *replay) command(step map[string]any) (string, map[string]any) {
	t := r.f.t
	name, ok := methodNames[fmt.Sprint(step["do"])]
	if !ok {
		t.Fatalf("no method for %v", step["do"])
	}
	body := deadlined(nil)
	for _, field := range []string{"manual", "version", "action", "key", "enabled", "scope", "expectedBuildId"} {
		if value, ok := step[field]; ok {
			body[field] = value
		}
	}
	switch name {
	case "download", "skip", "later":
		body["offer"] = r.f.offer
		if r.f.offer == "" {
			body["offer"] = "legacy"
		}
	case "open":
		body["ports"] = r.ports
	case "check":
		if body["manual"] == nil {
			body["manual"] = false
		}
	case "quit":
		// A request that is no record leaves a body of no admitted shape.
		request, _ := step["request"].(map[string]any)
		body["kind"] = request["kind"]
		body["deadlineAt"] = fmt.Sprintf("%.0f", request["deadlineAt"])
		body["eligibility"] = "eligible"
		if r.tape != nil && r.tape.unasked(r) {
			body["eligibility"] = "unconfirmed"
		} else if answer, ok := r.next(eligibilityQuery); ok && r.eligibility {
			body["eligibility"] = "relaunch"
			if _, thrown := answer.(map[string]any); thrown {
				body["eligibility"] = "unconfirmed"
			}
		}
		// The driver asks first and then tells Go it may not apply.
		if r.tape != nil && late(r, step) {
			body["eligibility"] = "unconfirmed"
		}
	}
	return name, body
}

// body is what the desktop sends for one scripted answer of a port.
func body(kind string, scripted any) map[string]any {
	fields, _ := scripted.(map[string]any)
	if fields["throws"] == "lost" {
		return map[string]any{"result": "lost"}
	}
	// Every field the port gave is sent, so one the answer does not have is
	// refused there and not dropped here.
	rest := func(taken ...string) map[string]any {
		out := map[string]any{}
		for name, value := range fields {
			if !slices.Contains(taken, name) && value != nil {
				out[name] = value
			}
		}
		return out
	}
	packaged := func(value any) map[string]any {
		update := value.(map[string]any)
		out := map[string]any{}
		for name, entry := range update {
			if name != "manifest" {
				out[name] = entry
			}
		}
		manifest, _ := update["manifest"].(map[string]any)
		maps.Copy(out, manifest)
		return out
	}
	switch rules.EffectKind(kind) {
	case rules.Publish:
		return map[string]any{"result": "done"}
	case rules.Apply, rules.ApplyQuitting, rules.ReadAutomatic, rules.WriteAutomatic,
		rules.ReadQuitPreference, rules.WriteQuitPreference:
		if fields == nil {
			return map[string]any{"result": "lost"}
		}
		out := rest("status")
		out["result"] = fields["status"]
		return out
	case rules.DescribeNotice:
		return map[string]any{"result": "notice", "notice": rest()}
	}
	if fields == nil {
		return map[string]any{"result": "done"}
	}
	if fields["ok"] != true {
		recovery := "unstated"
		if required, said := fields["recoveryRequired"].(bool); said {
			recovery = "not-required"
			if required {
				recovery = "required"
			}
		}
		out := rest("ok", "recoveryRequired")
		out["result"], out["recovery"] = "refused", recovery
		if end, named := out["retryAt"].(float64); named {
			out["retryAt"] = fmt.Sprintf("%.0f", end)
		}
		return out
	}
	switch rules.EffectKind(kind) {
	case rules.RecoverRetained:
		restored := rest("ok", "update")
		if fields["update"] != nil {
			restored["package"] = packaged(fields["update"])
		}
		return map[string]any{"result": "restored", "restored": restored}
	case rules.Discover:
		found := rest("ok", "release", "choices")
		release, available := fields["release"].(map[string]any)
		maps.Copy(found, release)
		found["available"] = available
		chosen, read := fields["choices"].(map[string]any)
		choices := map[string]any{"read": read}
		for name, value := range chosen {
			if value != nil {
				choices[name] = value
			}
		}
		found["choices"] = choices
		return map[string]any{"result": "found", "found": found}
	case rules.Transfer, rules.Import:
		out := rest("ok", "update")
		out["result"], out["package"] = "staged", packaged(fields["update"])
		return out
	}
	out := rest("ok")
	out["result"] = "done"
	return out
}

func (r *replay) answer(effect wire.ReleaseUpdateEffect, scripted any) {
	if r.tape != nil {
		r.tape.answer(r, effect, scripted)
		return
	}
	if fields, ok := scripted.(map[string]any); ok && fields["throws"] == "notice-timeout" {
		r.bounds[value(effect.Effect)] <- time.Time{}
		synctest.Wait()
		return
	}
	outcome := r.f.reply(effect, body(effect.Kind, scripted))
	// What the closed answer cannot say, a desktop reports as lost.
	if outcome.Code == codeMismatched {
		outcome = r.f.reply(effect, map[string]any{"result": "lost"})
	}
	if outcome.Status != "ok" {
		r.f.t.Fatalf("answer of %s %v: %s %s", effect.Kind, scripted, outcome.Status, outcome.Code)
	}
	synctest.Wait()
}

// take performs every effect there is, in order.
func (r *replay) take() {
	for {
		synctest.Wait()
		made := len(r.f.timers.all())
		effect := r.f.poll()
		if effect == nil {
			return
		}
		if timers := r.f.timers.all(); len(timers) > made {
			r.bounds[value(effect.Effect)] = timers[made]
		}
		r.calls = append(r.calls, call(r.f.t, *effect))
		if r.tape != nil {
			r.tape.add(r.f.t, "effect", legacyView(plain(r.f.t, effect)))
			r.observe()
		}
		if effect.Kind == string(rules.CancelPending) {
			continue
		}
		scripted, ok := r.next(effect.Kind)
		if effect.Effect == nil {
			continue
		}
		if effect.Kind == string(rules.Transfer) {
			r.download = *effect.Effect
		}
		switch {
		case ok:
			r.answer(*effect, scripted)
		case effect.Kind == string(rules.Publish):
			r.answer(*effect, nil)
		default:
			r.held[effect.Kind] = append(r.held[effect.Kind], *effect)
		}
	}
}

// --- the wire values as the table writes them ---

func plain(t *testing.T, value any) map[string]any {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func number(text any) any { return json.Number(fmt.Sprint(text)) }

func shown(t *testing.T, view wire.ReleaseUpdateView) map[string]any {
	out := plain(t, view)
	delete(out, "offer") // Legacy replay fixtures predate the opaque offer identity.
	null := func(fields map[string]any, names ...string) {
		for _, name := range names {
			if _, ok := fields[name]; !ok {
				fields[name] = nil
			}
		}
	}
	switch view.Phase {
	case "idle":
		if view.CheckedAt != nil {
			out["checkedAt"] = number(*view.CheckedAt)
		}
		null(out, "checkedAt")
	case "ready":
		null(out, "blockedBy")
	}
	if view.RetryAt != nil {
		out["retryAt"] = number(*view.RetryAt)
	}
	if notice, ok := out["notice"].(map[string]any); ok {
		null(notice, "blockedBy")
	}
	if progress, ok := out["progress"].(map[string]any); ok {
		for _, name := range []string{"receivedBytes", "totalBytes"} {
			if progress[name] != nil {
				progress[name] = number(progress[name])
			}
		}
	}
	return out
}

func update(t *testing.T, p *wire.ReleaseUpdatePackage) map[string]any {
	manifest := plain(t, p)
	out := map[string]any{"handle": p.Handle, "manifest": manifest}
	delete(manifest, "handle")
	if p.Notes != nil {
		out["notes"] = *p.Notes
		delete(manifest, "notes")
	}
	return out
}

func call(t *testing.T, e wire.ReleaseUpdateEffect) []any {
	out := []any{e.Kind}
	switch rules.EffectKind(e.Kind) {
	case rules.Publish:
		return append(out, shown(t, *e.View))
	case rules.Retain:
		return append(out, update(t, e.Package))
	case rules.Apply:
		out = append(out, update(t, e.Package))
		if e.ConfirmedVersion != nil {
			out = append(out, map[string]any{"kind": "interrupt-browser", "version": *e.ConfirmedVersion})
		}
		return out
	case rules.ApplyQuitting:
		return append(out, update(t, e.Package), map[string]any{
			"kind": rules.OrdinaryQuit, "deadlineAt": number(*e.DeadlineAt), "relaunch": false, "requestQuit": false,
		})
	case rules.Transfer, rules.SkipBuild, rules.DeferBuild:
		return append(out, *e.BuildId)
	case rules.MarkSeen:
		return append(out, *e.Key)
	case rules.WriteAutomatic:
		out = append(out, *e.Enabled)
		if e.Scope != nil {
			out = append(out, *e.Scope)
		}
		return out
	case rules.WriteQuitPreference:
		return append(out, *e.Enabled)
	case rules.DescribeNotice:
		var version any
		if e.Version != nil {
			version = *e.Version
		}
		return append(out, shown(t, *e.View), version, *e.Reuse)
	}
	return out
}

func settled(receipt map[string]any) map[string]any {
	if receipt["status"] == "accepted" {
		receipt["relaunch"] = false
	}
	return receipt
}

// entry is one completion as the table writes it.
func entry(t *testing.T, done completion) []any {
	out := []any{done.command}
	switch {
	case done.outcome.Code == "update_close_unconfirmed":
		return append(out, map[string]any{"rejects": "UPDATE_NOTICE_OUTCOME_UNKNOWN"})
	case done.outcome.Status != "ok":
		t.Fatalf("%s answered %s %s", done.command, done.outcome.Status, done.outcome.Code)
	case done.command == "applyOnNormalQuit":
		return append(out, settled(decode[map[string]any](t, done.outcome)))
	case strings.HasPrefix(done.command, "set"):
		written := decode[map[string]any](t, done.outcome)
		if written["status"] != "confirmed" {
			delete(written, "enabled")
		}
		return append(out, written)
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

var stepFields = []string{
	"do", "manual", "version", "action", "key", "enabled", "scope", "request", "expectedBuildId",
	"answer", "with", "progress", "at", "clock", "reply", "calls", "view", "done", "handoffSafe", "quit",
}

func (r *replay) step(step map[string]any, label string) {
	t := r.f.t
	for name := range step {
		if !slices.Contains(stepFields, name) {
			t.Fatalf("%s: unknown field %s", label, name)
		}
	}
	r.calls, r.done, r.replies = []any{}, []any{}, map[string][]any{}
	if replies, ok := step["reply"].(map[string]any); ok {
		for port, list := range replies {
			r.replies[port] = slices.Clone(list.([]any))
		}
	}
	at := r.f.clock.now
	if moved, ok := step["at"].(float64); ok {
		at = int64(moved)
	}
	r.f.clock.set(at, step["clock"] != "unreadable")
	switch {
	case step["do"] != nil:
		r.issue(step)
	case step["answer"] != nil:
		port := step["answer"].(string)
		if len(r.held[port]) == 0 {
			t.Fatalf("%s: unanswered %s", label, port)
		}
		effect := r.held[port][0]
		r.held[port] = r.held[port][1:]
		r.answer(effect, step["with"])
	case step["progress"] != nil:
		report := map[string]any{"effect": r.download}
		for name, field := range step["progress"].(map[string]any) {
			if amount, ok := field.(float64); ok {
				// A count that is not a plain integer is no decimal, so the
				// desktop cannot send it.
				field = fmt.Sprint(amount)
			}
			report[name] = field
		}
		if r.tape != nil {
			r.tape.add(t, "progress", report)
		}
		r.f.call("release.update.progress", report)
		synctest.Wait()
		r.observe()
	}
	r.take()
	if r.tape != nil {
		r.tape.completions(r)
		return
	}
	for len(r.completed) != 0 {
		r.done = append(r.done, entry(t, <-r.completed))
		synctest.Wait()
	}

	expected := []any{}
	for _, wanted := range step["calls"].([]any) {
		if wanted.([]any)[0] != eligibilityQuery {
			expected = append(expected, wanted)
		}
	}
	if got, want := canonical(t, r.calls), canonical(t, expected); got != want {
		t.Fatalf("%s: calls\n got %s\nwant %s", label, got, want)
	}
	state := r.f.state()
	if got, want := canonical(t, shown(t, state.View)), canonical(t, step["view"]); got != want {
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
	if got, want := sorted(r.done), sorted(step["done"]); !slices.Equal(got, want) {
		t.Fatalf("%s: done\n got %v\nwant %v", label, got, want)
	}
	if safe, ok := step["handoffSafe"].(bool); ok && state.HandoffSafe != safe {
		t.Fatalf("%s: handoffSafe %v", label, !safe)
	}
	if quit, ok := step["quit"]; ok {
		got := plain(t, state.Quit)
		if got["deadlineAt"] != nil {
			got["deadlineAt"] = number(got["deadlineAt"])
		}
		if receipt, ok := got["receipt"].(map[string]any); ok {
			got["receipt"] = settled(receipt)
		}
		if got, want := canonical(t, got), canonical(t, quit); got != want {
			t.Fatalf("%s: quit\n got %s\nwant %s", label, got, want)
		}
	}
	for port, left := range r.replies {
		if len(left) != 0 {
			t.Fatalf("%s: unused replies of %s", label, port)
		}
	}
}

// steps are the steps of a row after those of its given.
func (loaded table) steps(t *testing.T, row scenario) []map[string]any {
	out := []map[string]any{}
	for _, step := range slices.Concat(loaded.Givens[row.Given].Steps, row.Steps) {
		out = append(out, loaded.resolve(t, step).(map[string]any))
	}
	return out
}

// requestShape is the closed shape of a command's body.
func requestShape(method string) string {
	switch method {
	case "download", "skip", "later":
		return "ReleaseUpdateChoice"
	case "open":
		return "ReleaseUpdateOpen"
	case "check":
		return "ReleaseUpdateCheck"
	case "prepare":
		return "ReleaseUpdatePrepare"
	case "confirm":
		return "ReleaseUpdateConfirm"
	case "acknowledge":
		return "ReleaseUpdateAcknowledge"
	case "automatic":
		return "ReleaseUpdateAutomatic"
	case "onquit":
		return "ReleaseUpdateOnQuit"
	case "quit":
		return "ReleaseUpdateQuit"
	}
	return "ReleaseUpdateCommand"
}

// uncarried is why the wire cannot answer a row as written, empty when it can.
func (loaded table) uncarried(t *testing.T, row scenario) string {
	steps := loaded.steps(t, row)
	if steps[0]["do"] != "initialize" {
		return unopened
	}
	r := &replay{f: &fixture{t: t}, ports: every()}
	reported := func(port string, scripted any) bool {
		fields, _ := scripted.(map[string]any)
		if fields["during"] != nil {
			scripted = fields["then"]
			fields, _ = scripted.(map[string]any)
		}
		if port == eligibilityQuery || port == string(rules.CancelPending) || fields["throws"] != nil {
			return true
		}
		raw, err := json.Marshal(body(port, scripted))
		if err != nil {
			t.Fatal(err)
		}
		answer, ok := decodeAnswer(rules.EffectKind(port), raw)
		_, unknown := answer.(rules.Lost)
		return ok && !unknown
	}
	why := ""
	for _, step := range steps {
		if step["do"] != nil {
			name, sent := r.command(step)
			raw, err := json.Marshal(sent)
			if err != nil {
				t.Fatal(err)
			}
			request, _ := step["request"].(map[string]any)
			extra := len(request) > 2
			if wire.Validate(requestShape(name), raw) != nil || extra {
				return unshaped
			}
		}
		if port, ok := step["answer"].(string); ok && !reported(port, step["with"]) {
			why = unreported
		}
		replies, _ := step["reply"].(map[string]any)
		for port, list := range replies {
			for _, scripted := range list.([]any) {
				if !reported(port, scripted) {
					why = unreported
				}
			}
		}
	}
	return why
}

// The exchange of each row, as the desktop's driver is to have it with this
// adapter. Its TypeScript replay answers the driver from this file, so the
// rules behind those answers are the real ones. `-record` writes it again.
const wireExchange = "../../../../../../tests/fixtures/release-update-wire.json"

var record = flag.Bool("record", false, "write the recorded wire exchange")

// tape is the exchange of one row, step by step. Each value is written once.
type tape struct {
	values *[]string
	index  map[string]int
	steps  [][][]any
	state  int
}

func (p *tape) ref(t *testing.T, value any) int {
	text := canonical(t, value)
	found, ok := p.index[text]
	if !ok {
		found = len(*p.values)
		p.index[text] = found
		*p.values = append(*p.values, text)
	}
	return found
}

func (p *tape) write(event ...any) {
	last := len(p.steps) - 1
	p.steps[last] = append(p.steps[last], event)
}

func (p *tape) add(t *testing.T, kind string, value any) {
	p.write(kind, p.ref(t, value))
}

// legacyView projects the new opaque field out of the frozen exchange.
func legacyView(fields map[string]any) map[string]any {
	if view, ok := fields["view"].(map[string]any); ok {
		delete(view, "offer")
	}
	return fields
}

// observe records the state the adapter shows whenever it changed.
func (r *replay) observe() {
	if r.tape == nil || r.f.adapter.current() == nil {
		return
	}
	state := r.tape.ref(r.f.t, legacyView(plain(r.f.t, r.f.state())))
	if state != r.tape.state {
		r.tape.state = state
		r.tape.write("state", state)
	}
}

// request is whether a Quit request is one the driver sends.
func request(value any) bool {
	fields, ok := value.(map[string]any)
	at, number := fields["deadlineAt"].(float64)
	return ok && len(fields) == 2 && fields["kind"] == rules.OrdinaryQuit && number &&
		at >= 0 && at == math.Trunc(at) && at <= maximumBytes
}

// send records one command. It is false for one the driver refuses itself.
func (p *tape) send(r *replay, step map[string]any, name string, body map[string]any) bool {
	raw, err := json.Marshal(body)
	if err != nil {
		r.f.t.Fatal(err)
	}
	if wire.Validate(requestShape(name), raw) != nil || name == "quit" && !request(step["request"]) {
		return false
	}
	sent := maps.Clone(body)
	delete(sent, "deadlineMillis")
	delete(sent, "offer")
	p.write("send", name, p.ref(r.f.t, sent))
	return true
}

// unasked is whether the driver sends a Quit without asking the host what it
// can install: Go is busy or not yet initialized, so it cannot apply.
func (p *tape) unasked(r *replay) bool {
	busy := r.f.adapter.current() == nil || r.f.state().Initializing
	for _, kind := range []rules.EffectKind{
		rules.WriteAutomatic, rules.WriteQuitPreference, rules.RecoverRetained, rules.Discover, rules.Transfer,
		rules.Import, rules.Retain, rules.SkipBuild, rules.DeferBuild, rules.Apply,
	} {
		busy = busy || len(r.held[string(kind)]) != 0
	}
	return busy
}

// late is whether the driver has no time left to wait for a Quit.
func late(r *replay, step map[string]any) bool {
	fields, _ := step["request"].(map[string]any)
	at, ok := fields["deadlineAt"].(float64)
	now, readable := r.f.clock.Milliseconds()
	return !readable || ok && float64(now) >= at
}

var spelled = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,100}$`)

// closedChoice is whether the desktop's closed schema takes a port's choice: a
// confirmed one names its scope, a read one that is off says so, and neither has
// another field. It is true for an answer that is no choice.
func closedChoice(kind string, scripted any) bool {
	var fenced, scope string
	switch rules.EffectKind(kind) {
	case rules.ReadAutomatic:
		fenced, scope = "blocked", "download-and-install"
	case rules.WriteAutomatic:
		fenced, scope = "refused", "download-and-install"
	case rules.ReadQuitPreference:
		fenced, scope = "blocked", "install-on-normal-quit"
	case rules.WriteQuitPreference:
		fenced, scope = "refused", "install-on-normal-quit"
	default:
		return true
	}
	fields, ok := scripted.(map[string]any)
	only := func(names ...string) bool {
		for name := range fields {
			if !slices.Contains(names, name) {
				return false
			}
		}
		return ok
	}
	_, boolean := fields["enabled"].(bool)
	code, _ := fields["code"].(string)
	switch fields["status"] {
	case "confirmed":
		named := fields["scope"] == scope || fields["scope"] == nil && scope == "download-and-install"
		return boolean && named && only("status", "enabled", "scope")
	case fenced, "unknown":
		off := fenced == "refused" && only("status", "code") || fields["enabled"] == false && only("status", "enabled", "code")
		return spelled.MatchString(code) && off
	}
	return false
}

// answer replies as the driver does: with what the port gave, and lost, or no
// consent, for what the closed answer cannot hold. A notice write that timed out
// is lost to the driver, which remembers it itself.
func (p *tape) answer(r *replay, effect wire.ReleaseUpdateEffect, scripted any) {
	fields, _ := scripted.(map[string]any)
	sent := map[string]any{"result": "lost"}
	if fields["throws"] == nil {
		sent = body(effect.Kind, scripted)
		code, coded := sent["code"].(string)
		raw, err := json.Marshal(sent)
		if err != nil {
			r.f.t.Fatal(err)
		}
		_, ok := decodeAnswer(rules.EffectKind(effect.Kind), raw)
		switch {
		case effect.Kind == string(rules.ReadQuitPreference) && !closedChoice(effect.Kind, scripted):
			sent = map[string]any{"result": "blocked", "code": "UPDATE_QUIT_PREFERENCE_INVALID"}
		case effect.Kind == string(rules.WriteQuitPreference) && !closedChoice(effect.Kind, scripted):
			sent = map[string]any{"result": "unknown", "code": "UPDATE_QUIT_PREFERENCE_ACK_MISMATCH"}
		case !ok, coded && !spelled.MatchString(code), !closedChoice(effect.Kind, scripted):
			sent = map[string]any{"result": "lost"}
		}
	}
	p.write("answer", p.ref(r.f.t, map[string]any{"effect": value(effect.Effect), "kind": effect.Kind, "body": sent}))
	if outcome := r.f.reply(effect, sent); outcome.Status != "ok" {
		r.f.t.Fatalf("answer of %s %v: %s %s", effect.Kind, sent, outcome.Status, outcome.Code)
	}
	synctest.Wait()
	r.observe()
}

// completions records how the commands of one step ended, in a stable order.
func (p *tape) completions(r *replay) {
	ended := [][]string{}
	for len(r.completed) != 0 {
		done := <-r.completed
		outcome := map[string]any{"status": done.outcome.Status}
		if done.outcome.Code != "" {
			outcome["code"] = done.outcome.Code
		}
		if done.outcome.Data != nil {
			var data map[string]any
			if err := json.Unmarshal(done.outcome.Data, &data); err != nil {
				r.f.t.Fatal(err)
			}
			if _, ok := data["view"]; ok {
				var state wire.ReleaseUpdateState
				if err := json.Unmarshal(done.outcome.Data, &state); err != nil {
					r.f.t.Fatal(err)
				}
				state.View.Offer = nil
				outcome["data"] = state
			} else {
				outcome["data"] = done.outcome.Data
			}
		}
		ended = append(ended, []string{methodNames[done.command], canonical(r.f.t, outcome)})
		synctest.Wait()
	}
	slices.SortFunc(ended, slices.Compare)
	for _, done := range ended {
		p.write("done", done[0], p.ref(r.f.t, json.RawMessage(done[1])))
	}
}

// recorded runs one row and returns its exchange.
func recorded(t *testing.T, loaded table, row scenario, values *[]string, index map[string]int) [][][]any {
	p := &tape{values: values, index: index, state: -1}
	t.Run(row.Name, func(t *testing.T) {
		names, given := row.Ports, loaded.Givens[row.Given]
		if row.Given != "" {
			names = given.Ports
		}
		bubble(t, func(f *fixture) {
			r := &replay{
				f: f, ports: ported(), held: map[string][]wire.ReleaseUpdateEffect{},
				bounds: map[string]chan time.Time{}, completed: make(chan completion, 64), tape: p,
			}
			for _, name := range names {
				if name == eligibilityQuery {
					r.eligibility = true
					continue
				}
				r.ports[portFields[name]] = true
			}
			for index, step := range slices.Concat(given.Steps, row.Steps) {
				p.steps = append(p.steps, [][]any{})
				r.step(loaded.resolve(f.t, step).(map[string]any), fmt.Sprintf("step %d", index))
			}
		})
	})
	return p.steps
}

func TestTheRecordedWireExchangeIsCurrent(t *testing.T) {
	loaded := loadTable(t)
	values, index := []string{}, map[string]int{}
	rows := []string{}
	for _, row := range loaded.Cases {
		// Nothing crosses the wire before open, and the differing rows are not
		// held twice.
		if unwired[row.Name] == unopened || slices.Contains(changed, row.Name) {
			continue
		}
		steps := recorded(t, loaded, row, &values, index)
		rows = append(rows, canonical(t, row.Name)+":"+canonical(t, steps))
	}
	if t.Failed() {
		return
	}
	written := "{\n\"schema\":\"farol.release-update-wire/1\",\n\"values\":[\n" + strings.Join(values, ",\n") +
		"\n],\n\"rows\":{\n" + strings.Join(rows, ",\n") + "\n}\n}\n"
	if *record {
		if err := os.WriteFile(wireExchange, []byte(written), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	current, err := os.ReadFile(wireExchange)
	if err != nil {
		t.Fatal(err)
	}
	held, lines := strings.Split(string(current), "\n"), strings.Split(written, "\n")
	for index := range max(len(held), len(lines)) {
		was, is := "", ""
		if index < len(held) {
			was = held[index]
		}
		if index < len(lines) {
			is = lines[index]
		}
		if was != is {
			t.Fatalf("the recorded exchange is stale: run this test with -record\nline %d holds %s\nand is now    %s\nprevious held %v\nprevious new %v", index+1, was, is, held[max(0, index-8):index], lines[max(0, index-8):index])
		}
	}
}

func TestTheScenarioTableThroughTheMethods(t *testing.T) {
	loaded := loadTable(t)
	replayed, unsent, different := 0, 0, 0
	named := map[string]bool{}
	for _, row := range loaded.Cases {
		named[row.Name] = true
		switch {
		case unwired[row.Name] != "":
			unsent++
			// A listed row has to hold what it is listed for.
			if why := loaded.uncarried(t, row); why != unwired[row.Name] {
				t.Errorf("%s: listed for %q, found %q", row.Name, unwired[row.Name], why)
			}
			continue
		case slices.Contains(changed, row.Name):
			different++
			continue
		}
		replayed++
		t.Run(row.Name, func(t *testing.T) {
			names, given := row.Ports, loaded.Givens[row.Given]
			if row.Given != "" {
				names = given.Ports
			}
			bubble(t, func(f *fixture) {
				r := &replay{
					f: f, ports: ported(), held: map[string][]wire.ReleaseUpdateEffect{},
					bounds: map[string]chan time.Time{}, completed: make(chan completion, 64),
				}
				for _, name := range names {
					if name == eligibilityQuery {
						r.eligibility = true
						continue
					}
					if _, ok := r.ports[portFields[name]]; !ok {
						f.t.Fatalf("no port %s", name)
					}
					r.ports[portFields[name]] = true
				}
				for index, step := range slices.Concat(given.Steps, row.Steps) {
					r.step(loaded.resolve(f.t, step).(map[string]any), fmt.Sprintf("step %d", index))
				}
			})
		})
	}
	for _, name := range slices.Concat(slices.Collect(maps.Keys(unwired)), changed) {
		if !named[name] {
			t.Errorf("listed row does not exist: %s", name)
		}
	}
	if replayed+unsent+different != len(loaded.Cases) || unsent != len(unwired) || different != len(changed) {
		t.Errorf("rows unaccounted")
	}
	t.Logf("rows: %d replayed, %d the wire cannot carry, %d differing, %d total", replayed, unsent, different, len(loaded.Cases))
}
