package response

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/outcome"
)

const (
	invalidWorkspace = "invalid_computer_result"
	crossedWorkspace = "crossed_computer_response"
)

// Workspace judges an answer about the workspaces or their files. answers and
// refusal name the wire's forms of what the method gives and refuses with.
func Workspace(call Call, reply Reply, answers, refusal string, valid Shapes) Verdict {
	if reply.Status == "ok" {
		data, _ := reply.Data.(*document.Object)
		if reply.Code != "" || !reply.Held || data == nil || !valid(answers, data) {
			return unknown(invalidWorkspace)
		}
		data = content(data, call.Body, answers, valid)
		switch {
		case data == nil:
			return unknown(invalidWorkspace)
		case !echoes(call.Body, data, false):
			return unknown(crossedWorkspace)
		}
		return Verdict{Status: "ok", Data: data}
	}
	if reply.Code == "" {
		return unknown(invalidWorkspace)
	}
	verdict := Verdict{Status: reply.Status, Code: reply.Code}
	if !reply.Held {
		return verdict
	}
	data, _ := reply.Data.(*document.Object)
	if reply.Status != "refused" || data == nil || !valid(refusal, data) {
		return unknown(invalidWorkspace)
	}
	if asked := data.At("request"); data.Text("code") != reply.Code || asked != nil && !echoes(call.Body, asked, true) ||
		answers == "ComputerReadResponse" && !diagnosed(data) {
		return unknown(crossedWorkspace)
	}
	verdict.Refusal = data
	return verdict
}

// content checks what the wire's form cannot say, and gives nil for data that
// breaks it.
func content(data, body *document.Object, answers string, valid Shapes) *document.Object {
	ok := true
	switch answers {
	case "ComputerCatalogueResponse":
		ok = isList(data, "workspaces") && listed(data.List("workspaces"), valid)
	case "ComputerBootstrapResponse":
		ok = instructed(data, valid)
	case "ComputerReadResponse":
		size, length := outcome.Decimal(data.Text("bytes")), uint64(len(data.Text("text")))
		// Native text may omit the three-byte mark. Said, so that a write can keep
		// it: the reader of the answer cannot count bytes to learn of it.
		if ok = size <= 262144 && (size == length || size == length+3); ok && size != length {
			data = data.With("byteOrderMark", true)
		}
	case "ComputerListResponse":
		ok = isList(data, "entries") && named(data.List("entries"))
	case "ComputerSearchResponse":
		ok = isList(data, "matches") && found(data.List("matches"), body.Text("relativePath"), valid)
	}
	if !ok {
		return nil
	}
	return data
}

func isList(data *document.Object, name string) bool {
	value, _ := data.Member(name)
	_, ok := value.([]any)
	return ok
}

func listed(entries []any, valid Shapes) bool {
	seen := map[string]bool{}
	for _, value := range entries {
		entry, _ := value.(*document.Object)
		if entry == nil || !valid("ComputerCatalogueEntry", entry) || seen[entry.Text("workspaceId")] {
			return false
		}
		seen[entry.Text("workspaceId")] = true
		// Exactly one of two forms: verified, with both roots, or refused, with
		// neither and without the mark of a writable root.
		verified := !has(entry, "refusal") && has(entry, "root") && has(entry, "approvedRoot")
		refused := has(entry, "refusal") && !has(entry, "root") && !has(entry, "approvedRoot") && !has(entry, "writableByOthers")
		if !verified && !refused {
			return false
		}
	}
	return len(entries) <= 32
}

func instructed(data *document.Object, valid Shapes) bool {
	entries := data.List("instructions")
	complete, _ := data.Member("complete")
	said, flag := complete.(bool)
	if !flag || !isList(data, "instructions") || len(entries) > 33 {
		return false
	}
	total, all := uint64(0), true
	for _, value := range entries {
		entry, _ := value.(*document.Object)
		switch {
		case entry == nil:
			return false
		case valid("ComputerInstructionRead", entry):
			size, length := outcome.Decimal(entry.Text("bytes")), uint64(len(entry.Text("text")))
			if size != length && size != length+3 {
				return false
			}
			total += size
		case valid("ComputerInstructionMissing", entry):
		case valid("ComputerInstructionUnavailable", entry):
			all = false
		default:
			return false
		}
	}
	return total <= 65536 && said == all
}

func named(entries []any) bool {
	seen := map[string]bool{}
	for _, value := range entries {
		entry, ok := value.(string)
		name := strings.TrimSuffix(entry, "/")
		if !ok || !mutation.RelativePath(name) || strings.Contains(name, "/") || len(name) > 255 || seen[name] {
			return false
		}
		seen[name] = true
	}
	return len(entries) <= 500
}

func found(matches []any, scope string, valid Shapes) bool {
	for _, value := range matches {
		match, _ := value.(*document.Object)
		if match == nil || !valid("ComputerSearchMatch", match) {
			return false
		}
		path, line, text := match.Text("path"), outcome.Decimal(match.Text("line")), match.Text("text")
		if !mutation.RelativePath(path) || scope != "." && path != scope && !strings.HasPrefix(path, scope+"/") ||
			line == 0 || line > 1<<53-1 || utf8.RuneCountInString(text) > 500 ||
			strings.ContainsFunc(text, func(r rune) bool { return r != '\t' && (r < ' ' || r == 0x7F) }) {
			return false
		}
	}
	return len(matches) <= 100
}

// echoes says that an answer names the request it is given to. A window of a
// file is compared only where a refusal repeats the whole request.
func echoes(body, answer *document.Object, whole bool) bool {
	for _, name := range body.Keys() {
		if name == "range" && !whole {
			continue
		}
		value, _ := body.Member(name)
		held, _ := answer.Member(name)
		if !equal(value, held) {
			return false
		}
	}
	return !whole || len(body.Keys()) == len(answer.Keys())
}

var digest = regexp.MustCompile("^[a-f0-9]{64}$")

// diagnosed says that a refused read tells all of why, or nothing.
func diagnosed(refusal *document.Object) bool {
	if !has(refusal, "stage") && !has(refusal, "reason") && !has(refusal, "diagnosticBinding") {
		return true
	}
	return digest.MatchString(refusal.Text("diagnosticBinding")) && refusal.Text("code") == "WORKSPACE_PATH_REFUSED" &&
		refusal.Text("source") == "native-workspace" && Diagnostic(refusal.Text("stage"), refusal.Text("reason"))
}

// Diagnostic says that a stage of opening a file can fail for a reason.
func Diagnostic(stage, reason string) bool {
	switch stage {
	case "policy":
		return reason == "policy_denied"
	case "root":
		return reason == "unsafe_root" || reason == "os_permission_denied"
	case "ancestor":
		return reason == "link_not_supported" || reason == "os_permission_denied"
	case "target":
		return reason == "link_not_supported" || reason == "hardlink_not_supported" || reason == "os_permission_denied"
	}
	return false
}
