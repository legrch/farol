package session

import (
	"encoding/base64"
	"slices"
	"strings"
)

const (
	// unanswered ends the description of a call whose result never arrived.
	unanswered = " was called but no result was delivered before compaction."
	// The lengths a history's identities and names are cut to, in UTF-16 units.
	operationUnits = 160
	receiptUnits   = 512
	// tokenPoints bounds an output that is itself a receipt.
	tokenPoints = 160
	// markerPrefix begins the form a history carries a checkpoint in, as the
	// desktop writes it.
	markerPrefix = "farol-checkpoint-v1:"
)

// Checkpoints is the ids of the checkpoints a history names: in the ciphertext
// of a compaction item, or on a line of a message. A marker that does not read
// names none; the desktop refuses such a history before it asks for a summary.
func Checkpoints(history []any) []string {
	var ids []string
	read := func(marker string) {
		payload, ok := strings.CutPrefix(marker, markerPrefix)
		if !ok {
			return
		}
		data, err := base64.RawURLEncoding.Strict().DecodeString(payload)
		if err != nil {
			return
		}
		envelope, _ := Parse(data)
		if id, _ := field(envelope, "checkpointId").(string); id != "" {
			ids = append(ids, id)
		}
	}
	for _, item := range history {
		if sealed, ok := field(item, "encrypted_content").(string); ok && field(item, "type") == "compaction" {
			read(sealed)
			continue
		}
		written, _ := field(item, "content").(string)
		blocks, _ := field(item, "content").([]any)
		for _, block := range blocks {
			part, _ := field(block, "text").(string)
			written += part
		}
		for line := range strings.SplitSeq(written, "\n") {
			read(line)
		}
	}
	return ids
}

// field is the named member of an object, or nil.
func field(value any, name string) any {
	object, _ := value.(Object)
	for _, member := range object {
		if member.Name == name {
			return member.Value
		}
	}
	return nil
}

// Proven is what a history proves about tool effects, independent of any
// summary of it. After a compaction the older effects survive only in the
// checkpoint the history carries, which was reconciled when it was made, so its
// receipts and unknown outcomes carry forward: a later summary can neither cite
// a receipt nothing proves nor quietly forget an unknown effect. carried is nil
// for a history that brings no checkpoint.
func Proven(history []any, carried *Content) Facts {
	var facts Facts
	cited := map[string]bool{}
	receipt := func(ref string) {
		if !cited[ref] {
			cited[ref] = true
			facts.Receipts = append(facts.Receipts, ref)
		}
	}
	known := map[string]int{}
	if carried != nil {
		for _, item := range carried.CompletedWork {
			for _, ref := range item.EvidenceRefs {
				receipt(ref)
			}
			if len(item.EvidenceRefs) > 0 {
				facts.CarriedWork = append(facts.CarriedWork, item)
			}
		}
		// A repeated operation keeps its place and takes its last description.
		for _, entry := range carried.UnknownOutcomes {
			if at, ok := known[entry.OperationRef]; ok {
				facts.Unresolved[at] = entry
				continue
			}
			known[entry.OperationRef] = len(facts.Unresolved)
			facts.Unresolved = append(facts.Unresolved, entry)
		}
	}

	var calls []string
	names, delivered, ended := map[string]string{}, map[string]bool{}, map[string]bool{}
	for _, candidate := range history {
		object, ok := candidate.(Object)
		if !ok {
			continue
		}
		item := map[string]any{}
		for _, member := range object {
			item[member.Name] = member.Value
		}
		id, _ := item["call_id"].(string)
		if id == "" {
			continue
		}
		switch item["type"] {
		case "function_call", "custom_tool_call":
			if _, seen := names[id]; !seen {
				calls = append(calls, id)
			}
			names[id] = "A tool"
			if name, _ := item["name"].(string); name != "" {
				names[id] = head(name, operationUnits)
			}
		case "function_call_output", "custom_tool_call_output":
			delivered[id], ended[head(id, operationUnits)] = true, true
			receipt(head(id, receiptUnits))
			// A tool that answers with a receipt token is cited by it too.
			token, _ := item["output"].(string)
			if token != "" && points(token) <= tokenPoints && !strings.ContainsFunc(token, space) {
				receipt(token)
			}
		}
	}

	// A carried unknown outcome ends when its result arrives.
	facts.Unresolved = slices.DeleteFunc(facts.Unresolved, func(u Unresolved) bool { return ended[u.OperationRef] })
	open := map[string]bool{}
	for _, entry := range facts.Unresolved {
		open[entry.OperationRef] = true
	}
	for _, id := range calls {
		ref := head(id, operationUnits)
		if delivered[id] || open[ref] {
			continue
		}
		open[ref] = true
		facts.Unresolved = append(facts.Unresolved, Unresolved{OperationRef: ref, Description: names[id] + unanswered})
	}
	return facts
}
