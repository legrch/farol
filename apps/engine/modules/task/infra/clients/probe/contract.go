package probe

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// The files of the baseline, in the order its digest takes them.
var baseFiles = []string{
	"v2/ThreadStartParams.json",
	"DynamicToolCallParams.json",
	"ServerRequest.json",
	"ClientRequest.json",
	"v2/ThreadListParams.json",
	"v2/ThreadReadResponse.json",
}

var printed = regexp.MustCompile(`^codex-cli ([0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?)\s*$`)

// versionOf is the version that `codex --version` printed, empty for anything
// else.
func versionOf(output string) string {
	if match := printed.FindStringSubmatch(output); match != nil {
		return match[1]
	}
	return ""
}

// file is one schema file as it was read.
type file struct {
	name  string
	bytes []byte
	value map[string]any
}

// source reads one file of a generated schema. Its errors are closed codes.
type source func(name string) (file, error)

func refuse(code string) error {
	return &domain.CodexFailure{Code: code}
}

func (read source) all(names []string) ([]file, schemas, error) {
	files, by := make([]file, 0, len(names)), schemas{}
	for _, name := range names {
		found, err := read(name)
		if err != nil {
			return nil, nil, err
		}
		found.name = name
		files, by[name] = append(files, found), found.value
	}
	return files, by, nil
}

// digest is over the lines and then the name and the bytes of every file, each
// ended by a zero byte. A saved proof is compared with it, so it never changes.
func digest(files []file, lines ...string) string {
	sum := sha256.New()
	put := func(data []byte) { _, _ = sum.Write(data); _, _ = sum.Write([]byte{0}) }
	for _, line := range lines {
		put([]byte(line))
	}
	for _, one := range files {
		put([]byte(one.name))
		put(one.bytes)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func methods(schema any, method string) bool {
	return slices.ContainsFunc(list(child(schema, "oneOf")), func(candidate any) bool {
		return includes(child(candidate, "properties", "method", "enum"), method)
	})
}

// base proves the ordinary App Server contract and digests it.
func (read source) base(output string) (held string, client any, err error) {
	version := versionOf(output)
	if version == "" {
		return "", nil, refuse(codex.VersionInvalid)
	}
	files, by, err := read.all(baseFiles)
	if err != nil {
		return "", nil, err
	}
	thread := by["v2/ThreadReadResponse.json"]
	switch client = by["ClientRequest.json"]; {
	case child(by["v2/ThreadStartParams.json"], "properties", "dynamicTools", "items", "$ref") != any(definitions+"DynamicToolSpec"):
		return "", nil, refuse(codex.DynamicToolsLacking)
	case !required(by["DynamicToolCallParams.json"], "threadId", "turnId", "callId", "tool", "arguments"),
		!methods(by["ServerRequest.json"], "item/tool/call"):
		return "", nil, refuse(codex.CorrelationLacking)
	case !present(child(by["v2/ThreadListParams.json"], "properties", "parentThreadId")),
		!present(child(by["v2/ThreadListParams.json"], "properties", "ancestorThreadId")),
		!present(child(thread, "definitions", "Thread", "properties", "parentThreadId")):
		return "", nil, refuse(codex.DescendantsLacking)
	case !ofType(child(thread, "definitions", "ThreadItem", "oneOf"), "collabAgentToolCall", func(any) bool { return true }):
		return "", nil, refuse(codex.AgentsLacking)
	case !methods(client, "thread/compact/start"):
		return "", nil, refuse(codex.CompactionLacking)
	}
	return digest(files, version), client, nil
}

// handoff proves the experimental methods and answers of a saved project handoff
// over the baseline read with them.
func (read source) handoff(output string) (codex.Witness, error) {
	base, client, err := read.base(output)
	if err != nil {
		return codex.Witness{}, err
	}
	files, by, err := read.all(handoffFiles)
	if err != nil {
		return codex.Witness{}, err
	}
	if !handsOff(client, by) {
		return codex.Witness{}, refuse(codex.HandoffLacking)
	}
	return codex.Witness{BaseSchemaSHA256: base, SchemaSHA256: digest(files, base)}, nil
}

// control is one further proof over the handoff: its files, what they must say
// and the code of a Codex that lacks it.
type control struct {
	kind, lacking string
	files         []string
	proves        func(schemas) bool
}

func (read source) control(output string, c control) (codex.Witness, error) {
	before, err := read.handoff(output)
	if err != nil {
		return codex.Witness{}, err
	}
	files, by, err := read.all(c.files)
	if err != nil {
		return codex.Witness{}, err
	}
	// Mixed snapshots are refused before anything is said of what Codex lacks.
	after, err := read.handoff(output)
	if err != nil {
		return codex.Witness{}, err
	}
	if after != before {
		return codex.Witness{}, refuse(codex.TaskSourceChanged)
	}
	if !c.proves(by) {
		return codex.Witness{}, refuse(c.lacking)
	}
	return codex.Witness{BaseSchemaSHA256: before.SchemaSHA256, SchemaSHA256: digest(files, c.kind, before.SchemaSHA256)}, nil
}

// A follow-up loads the stored thread under the same settings as a start.
func resumes(client any, read schemas) bool {
	params := read.of("ThreadResumeParams", "")
	fields := child(params, "properties")
	return requests(client, "thread/resume", "ThreadResumeParams", params) &&
		child(params, "type") == any("object") && required(params, "threadId") &&
		shaped(child(fields, "threadId"), "string") && shaped(child(fields, "excludeTurns"), "boolean") &&
		shaped(child(fields, "cwd"), "string|null") && shaped(child(fields, "model"), "string|null") &&
		shaped(child(fields, "sandbox"), "nullable-ref:SandboxMode") &&
		shaped(child(fields, "approvalPolicy"), "nullable-ref:AskForApproval")
}

// followup: a completed parent is found through its turns, latest first.
var followup = control{kind: codex.FollowupKind, lacking: codex.FollowupLacking,
	files: []string{"ClientRequest.json", "v2/ThreadTurnsListParams.json", "v2/ThreadTurnsListResponse.json",
		"v2/ThreadResumeParams.json", "v2/ThreadResumeResponse.json", "v2/TurnStartParams.json", "v2/TurnStartResponse.json"},
	proves: func(read schemas) bool {
		client, turns := read["ClientRequest.json"], read.of("ThreadTurnsListParams", "")
		return resumes(client, read) && requests(client, "thread/turns/list", "ThreadTurnsListParams", turns) &&
			requests(client, "turn/start", "TurnStartParams", read.of("TurnStartParams", "")) &&
			shaped(child(turns, "properties", "sortDirection"), "nullable-ref:SortDirection") &&
			admits(child(turns, "definitions", "SortDirection"), "desc")
	}}

// interrupt: the request takes the thread and the turn and nothing else, and a
// turn can be reported interrupted.
var interrupt = control{kind: codex.InterruptKind, lacking: codex.InterruptLacking,
	files: []string{"ClientRequest.json", "v2/TurnInterruptParams.json", "v2/TurnInterruptResponse.json", "v2/ThreadTurnsListResponse.json"},
	proves: func(read schemas) bool {
		params := read.of("TurnInterruptParams", "")
		return requests(read["ClientRequest.json"], "turn/interrupt", "TurnInterruptParams", params) &&
			child(params, "type") == any("object") && len(record(child(params, "properties"))) == 2 &&
			shaped(child(params, "properties", "threadId"), "string") && shaped(child(params, "properties", "turnId"), "string") &&
			len(list(child(params, "required"))) == 2 && required(params, "threadId", "turnId") &&
			child(read.of("TurnInterruptResponse", ""), "type") == any("object") &&
			admits(read.of("ThreadTurnsListResponse", "TurnStatus"), "interrupted")
	}}

// message: a turn start and a steer take a client message ID, the turn's user
// message gives it back and its items can be asked oldest first.
var message = control{kind: codex.MessageKind, lacking: codex.MessageLacking,
	files: []string{"v2/TurnStartParams.json", "v2/TurnSteerParams.json", "v2/ThreadItemsListParams.json", "v2/ThreadItemsListResponse.json"},
	proves: func(read schemas) bool {
		items := read.of("ThreadItemsListParams", "")
		given, known := itemVariants(read.of("ThreadItemsListResponse", ""))
		named := func(item any) bool {
			return required(item, "id", "type") && shaped(child(item, "properties", "clientId"), "string|null")
		}
		return known && ofType(given, "userMessage", named) && everyItem(given, "userMessage", named) &&
			shaped(child(items, "properties", "sortDirection"), "nullable-ref:SortDirection") &&
			admits(child(items, "definitions", "SortDirection"), "asc") &&
			shaped(child(read.of("TurnStartParams", ""), "properties", "clientUserMessageId"), "string|null") &&
			shaped(child(read.of("TurnSteerParams", ""), "properties", "clientUserMessageId"), "string|null")
	}}

// unattended: what a turn sends and a started thread answers can say that nobody
// is asked and that both temporary directories stay closed. A handoff without it
// is one that cannot be left alone.
var unattended = control{kind: "codex-unattended-schema/v1", lacking: codex.HandoffLacking,
	files: []string{"ClientRequest.json", "v2/ThreadStartResponse.json"},
	proves: func(read schemas) bool {
		for _, source := range []any{read["ClientRequest.json"], read.of("ThreadStartResponse", "")} {
			if !admits(child(source, "definitions", "AskForApproval"), "never") || !closes(child(source, "definitions", "SandboxPolicy")) {
				return false
			}
		}
		return true
	}}

// witness keeps the proof or the closed code of why there is none. A code of the
// baseline is not one of a Task source: such a proof is only unconfirmed.
func witness(found codex.Witness, err error) codex.Witness {
	if err == nil {
		return found
	}
	var failed *domain.CodexFailure
	if errors.As(err, &failed) && slices.Contains([]string{codex.SchemaUnsafe, codex.SchemaInvalid, codex.HandoffLacking,
		codex.FollowupLacking, codex.MessageLacking, codex.InterruptLacking, codex.TaskSourceChanged}, failed.Code) {
		return codex.Witness{Code: strings.Clone(failed.Code)}
	}
	return codex.Witness{Code: codex.TaskSourceUnconfirmed}
}
