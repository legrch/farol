package outcome

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Every recorded word that a class and a code alone decide. Repeated operation
// IDs and the order of the calls are the registry's, which reads them too.
func TestFailedIsTheRecordedOne(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../tests/fixtures/mcp-golden/failure-words.json")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := document.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	reads := strings.Fields("task.codex.selected.read task.handoff.catalogue task.handoff.list task.handoff.status task.handoff.result task.handoff.operation")
	effects := strings.Fields("task.handoff.create task.handoff.message task.handoff.continue task.handoff.stop")
	own := strings.Fields("computer.workspace.write computer.workspace.edit computer.workspace.mutation.read computer.workspace.remove computer.process.start computer.process.read computer.process.cancel computer.connector.verification operation.log.lookup")
	offer, err := catalogue.Judge(append(append(reads, effects...), own...), true)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]catalogue.Kind{}
	for _, tool := range catalogue.Served(offer) {
		kinds[tool.Name] = tool.Kind
	}
	compared := 0
	list := rows.([]any)
	for i, value := range list {
		row := value.(*document.Object)
		if row.Text("status") == "" {
			continue
		}
		compared++
		got := Failed(row.Text("tool"), kinds[row.Text("tool")], Failure{
			Status: row.Text("status"), Code: row.Text("code"), Reason: row.Text("engine.nativeRefusalReason"),
			Write: true, Resent: i >= len(list)-6 && (len(list)-i)%2 == 1,
		})
		if got != row.Text("message") {
			t.Errorf("%d %s %s\ngot  %s\nwant %s", i, row.Text("tool"), row.Text("code"), got, row.Text("message"))
		}
	}
	if compared < 250 {
		t.Errorf("%d rows", compared)
	}
}

// What an effect is told never claims more than is known.
func TestFailedNeverClaimsTooMuch(t *testing.T) {
	for _, kind := range []catalogue.Kind{catalogue.Change, catalogue.Start, catalogue.Cancel, catalogue.Task} {
		lost := Failed("x", kind, Failure{Status: "unknown", Code: "GOLDEN_UNLISTED"})
		if lost != maybe[kind] || strings.Contains(lost, "nothing.") {
			t.Errorf("%s: %q", kind, lost)
		}
		refused := Failed("x", kind, Failure{Status: "refused", Code: "GOLDEN_UNLISTED"})
		resent := Failed("x", kind, Failure{Status: "refused", Code: "GOLDEN_UNLISTED", Resent: true})
		if !strings.HasPrefix(refused, not[kind]) || !strings.Contains(resent, before[kind]) {
			t.Errorf("%s: %q, %q", kind, refused, resent)
		}
	}
}

const repository = "../../../../../../"

// Where a code that a tool answers with can be written.
var written = []string{
	"pkg/envelope", "pkg/server", "pkg/socket",
	"apps/engine/modules/computer/inbound/rpc/{connector,mutation,process}", "apps/engine/modules/computer/inbound/peers/workspace",
	"apps/engine/modules/computer/infra/connector",
	"apps/engine/modules/computer/app/services/{authority,mutation,process,workspace}", "apps/engine/modules/computer/app/capabilities/{authority,browse,command,connector,dispatch,execution,mutation,process,registry,reservation}",
	"apps/engine/modules/computer/domain/{authority,browse,connector,fence,folder,mutation,process,workspace}",
	"apps/engine/modules/task/inbound/rpc/selection", "apps/engine/modules/task/inbound/peers/{control,thread}",
	"apps/engine/modules/task/domain/task", "apps/engine/modules/task/app/services/{handoff,profile}",
	"apps/engine/modules/task/app/ports/capability",
}

var code = regexp.MustCompile(`"((?:AUTHORITY|BACKEND|CAPABILITY|COMPUTER|CONNECTOR|OWNER|PROCESS|SETTINGS|TASK|WORKSPACE)_[A-Z0-9_]*[A-Z0-9]|(?:backend|capability|computer|connector|crossed|duplicate|handler|handshake|invalid|owner|request|reserved|response|selected|uncorrelated|wrong|oversized)_[a-z0-9_]*[a-z0-9]|backpressure)"`)

// known is testdata/codes.json: every code, under the step its answer must say
// and a tool that can answer it, then the codes that the status alone tells, and
// the sentence each status gives by itself.
type known struct {
	Steps     [][3]string `json:"steps"`
	ByStatus  []string    `json:"byStatus"`
	Sentences [][3]string `json:"sentences"`
}

func codes(t *testing.T) (known, map[string]catalogue.Kind) {
	t.Helper()
	raw, err := os.ReadFile("testdata/codes.json")
	if err != nil {
		t.Fatal(err)
	}
	var k known
	if err := json.Unmarshal(raw, &k); err != nil {
		t.Fatal(err)
	}
	reads := strings.Fields("task.codex.selected.read task.handoff.catalogue task.handoff.list task.handoff.status task.handoff.result task.handoff.operation")
	effects := strings.Fields("task.handoff.create task.handoff.message task.handoff.continue task.handoff.stop")
	own := strings.Fields("computer.workspace.write computer.workspace.edit computer.workspace.mutation.read computer.workspace.remove computer.process.start computer.process.read computer.process.cancel computer.process.list computer.process.input computer.connector.verification operation.log.lookup")
	offer, err := catalogue.Judge(append(append(reads, effects...), own...), true)
	if err != nil {
		t.Fatal(err)
	}
	// The owner's full commands, so that their tools are among those named.
	offer.Commands = authority.FullCommands
	kinds := map[string]catalogue.Kind{}
	for _, tool := range catalogue.Served(offer) {
		kinds[tool.Name] = tool.Kind
	}
	return k, kinds
}

// A code that is new in the sources belongs in testdata/codes.json, with words
// of its own unless its status alone says the next step.
func TestFailedHoldsEveryCodeOfTheSources(t *testing.T) {
	k, kinds := codes(t)
	held := slices.Clone(k.ByStatus)
	for _, row := range k.Steps {
		for _, c := range strings.Fields(row[2]) {
			held = append(held, c)
			if said := Failed(row[0], kinds[row[0]], Failure{Status: "refused", Code: c}); !strings.Contains(said, row[1]) {
				t.Errorf("%s %s: %q does not say %q", row[0], c, said, row[1])
			}
		}
	}
	found := 0
	for _, pattern := range written {
		folders := []string{pattern}
		if head, rest, braced := strings.Cut(pattern, "{"); braced {
			folders = nil
			for name := range strings.SplitSeq(strings.TrimSuffix(rest, "}"), ",") {
				folders = append(folders, head+name)
			}
		}
		for _, folder := range folders {
			files, err := filepath.Glob(repository + folder + "/*.go")
			if err != nil || len(files) == 0 {
				t.Fatal("no sources in", folder, err)
			}
			for _, file := range files {
				if strings.HasSuffix(file, "_test.go") {
					continue
				}
				raw, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				for _, match := range code.FindAllStringSubmatch(string(raw), -1) {
					found++
					if _, tool := kinds[match[1]]; !tool && !slices.Contains(held, match[1]) {
						t.Errorf("%s: %s is in no row", folder, match[1])
					}
				}
			}
		}
	}
	if found < 200 {
		t.Errorf("%d codes found", found)
	}
}

// No code, known or not, makes an answer claim more than is known or carry a
// path or an ID.
func TestFailedNeverInvitesAnUnsafeRepeat(t *testing.T) {
	k, kinds := codes(t)
	all := append(slices.Clone(k.ByStatus), "A_CODE_NOBODY_WROTE")
	for _, row := range k.Steps {
		all = append(all, strings.Fields(row[2])...)
	}
	nothing := regexp.MustCompile(`(?:changed|started|cancelled) nothing|sent no input|did not`)
	doNot := regexp.MustCompile(`(?i)do not (?:send|start) it again`)
	offers := regexp.MustCompile(`is safe|A new (?:attempt|request) needs`)
	private := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}|\bt-[0-9a-f]{24}|(?:^|\s)/\w`)
	for tool, kind := range kinds {
		for _, status := range []string{"refused", "unavailable", "unsupported", "unknown"} {
			for _, c := range all {
				text := Failed(tool, kind, Failure{Status: status, Code: c})
				bad := func(rule string) { t.Errorf("%s %s %s: %s: %q", tool, status, c, rule, text) }
				if len(text) <= 20 || len(text) >= 520 || private.MatchString(text) {
					bad("shape")
				}
				if (strings.Contains(text, "do not try again") || strings.Contains(text, "Do not work around it")) && offers.MatchString(text) && kind != catalogue.Read {
					bad("offers a new attempt where it says not to try")
				}
				switch {
				case kind != catalogue.Read && status != "unknown":
					// Where a record under this ID may say otherwise, reading it is the step.
					if c == "COMPUTER_MUTATION_OPERATION_CONFLICT" || c == "TASK_OPERATION_IN_PROGRESS" {
						if !strings.Contains(text, "_read") {
							bad("names no record")
						}
					} else if !nothing.MatchString(text) {
						bad("does not say that nothing happened")
					}
				case kind != catalogue.Read:
					if !doNot.MatchString(text) || offers.MatchString(text) {
						bad("invites a repeat")
					}
				case status == "unknown" || status == "unavailable":
					if tool == "computer_mutation_read" && !strings.Contains(text, "is safe") {
						continue
					}
					if !strings.Contains(text, "calling it again is safe") || strings.Contains(text, "do not repeat") || strings.Contains(text, "do not call") {
						bad("stops a safe repeat")
					}
				}
				if back, looks := readsBack[tool]; looks && status == "unknown" && back.never != "" && !strings.Contains(text, back.never) {
					bad("lets the effect be sent again")
				}
			}
		}
	}
}

// The sentence each status gives by itself, which is all a code without its own
// text says, and the page that gives a caller the same ones.
func TestFailedSaysWhatTheReferenceSays(t *testing.T) {
	k, kinds := codes(t)
	for _, row := range k.Sentences {
		if got := Failed(row[0], kinds[row[0]], Failure{Status: row[1], Code: "A_CODE_NOBODY_WROTE"}); got != row[2] {
			t.Errorf("%s %s: %q", row[0], row[1], got)
		}
	}
	for code, want := range map[string]string{
		"WORKSPACE_EDIT_OVERLAP":             "That change was not made. Two edits cover the same text. Merge them. A new attempt needs a new operationId.",
		"WORKSPACE_MUTATION_OUTCOME_UNKNOWN": "Farol does not know whether that change was made: do not send it again. Read the file and compare.",
	} {
		status := "refused"
		if strings.HasSuffix(code, "_UNKNOWN") {
			status = "unknown"
		}
		if got := Failed("computer_mutation_read", catalogue.Read, Failure{Status: status, Code: code, Recorded: true}); got != want {
			t.Errorf("%s: %q", code, got)
		}
	}
	page, err := os.ReadFile(repository + "docs/reference/tool-answers.md")
	if err != nil {
		t.Fatal(err)
	}
	newAttempt := regexp.MustCompile(` A new (?:attempt|request) needs.*$`)
	for tool, kind := range kinds {
		if kind == catalogue.Read {
			continue
		}
		for _, status := range []string{"refused", "unknown"} {
			sentence := Failed(tool, kind, Failure{Status: status, Code: "A_CODE_NOBODY_WROTE"})
			if !strings.Contains(string(page), newAttempt.ReplaceAllString(sentence, "")) {
				t.Errorf("%s %s is not on the page: %q", tool, status, sentence)
			}
		}
	}
	for _, sentence := range before {
		if !strings.Contains(string(page), sentence) {
			t.Errorf("not on the page: %q", sentence)
		}
	}
}
