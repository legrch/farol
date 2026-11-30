package mutation

import (
	"encoding/json"

	domain "github.com/legrch/farol/modules/computer/domain/mutation"
)

// retainKind orders the deletion of one group on the unlink path and says
// which groups need the swap: an output terminal and its chunks refuse in every
// build when either is removed first, so only a verified copy can drop them.
type retainKind uint8

const (
	// retainSingle is a record with no child that must go first: a file
	// mutation, a process intent or a terminal without output, a scratch or
	// self-test parent that has no child.
	retainSingle retainKind = iota
	// retainChild is a record that binds a parent: a scratch cleanup or file
	// cleanup child, a self-test marker. It is removed before its parent.
	retainChild
	// retainTerminal is a process terminal with at least one output chunk.
	retainTerminal
	// retainChunk is a process output chunk.
	retainChunk
)

// retainRecord is what the retention pass needs to know about one decoded
// record: which keys it is bound to, whether it outlives settled history, and
// where it sits in a child-first deletion.
type retainRecord struct {
	kind      retainKind
	protected bool
	links     []string
}

// swapOnly reports whether a group holding this record can only leave through
// a verified copy.
func (k retainKind) swapOnly() bool { return k == retainTerminal || k == retainChunk }

// classifyRetained decodes one stored record with the codecs every build uses
// and returns its links and protection. An undecodable record, a record of
// another owner, profile or computer, and a record stored under a name that is
// not its key are refused: they refuse in every build today and stay untouched.
// exists says whether a name is in the listing, because a scratch parent's
// cleanup child and a self-test parent's marker are optional. A terminal's
// chunks are always linked, so a missing chunk reaches the planner as a link to
// a missing key and aborts the plan.
func classifyRetained(selection SettledSelection, key string, raw []byte, exists func(string) bool) (retainRecord, error) {
	var header struct {
		Version uint8           `json:"schemaVersion"`
		Kind    string          `json:"kind"`
		Record  json.RawMessage `json:"record"`
	}
	if decodeStrict(raw, &header) != nil {
		return retainRecord{}, errRetentionStore
	}
	var (
		identity domain.Identity
		wantKey  string
		out      retainRecord
		err      error
	)
	switch {
	case header.Version == 2 && header.Kind == "workspace_owner_mutation", header.Version == 3 && header.Kind == "workspace_connector_mutation", header.Version == scratchVersion && header.Kind == scratchKind:
		state, derr := decode(raw)
		if derr != nil {
			return retainRecord{}, errRetentionStore
		}
		identity = state.Binding().Identity
		out.protected = state.Phase() == domain.Prepared || state.Phase() == domain.OutcomeUnknown
		if header.Version == scratchVersion && header.Kind == scratchKind {
			if child, cerr := scratchCleanupKey(identity); cerr == nil && exists(child) {
				out.links = append(out.links, child)
			}
		}
	case header.Version == scratchCleanupVersion && header.Kind == scratchCleanupKind:
		state, derr := decodeScratchCleanup(raw)
		if derr != nil || state == nil {
			return retainRecord{}, errRetentionStore
		}
		identity = state.Binding().Creation.Identity
		if wantKey, err = scratchCleanupKey(identity); err != nil {
			return retainRecord{}, errRetentionStore
		}
		parent, perr := recordKey(identity)
		if perr != nil {
			return retainRecord{}, errRetentionStore
		}
		out.kind, out.links = retainChild, []string{parent}
		out.protected = state.Phase() == domain.Prepared || state.Phase() == domain.OutcomeUnknown
	case header.Version == scratchFileCleanupVersion && header.Kind == scratchFileCleanupKind:
		state, derr := decodeScratchFileCleanup(raw)
		if derr != nil || state == nil {
			return retainRecord{}, errRetentionStore
		}
		inventory := state.Inventory()
		identity = inventory.Creation.Creation.Identity
		if wantKey, err = scratchCleanupKey(identity); err != nil {
			return retainRecord{}, errRetentionStore
		}
		parent, perr := recordKey(identity)
		file, ferr := recordKey(inventory.Mutation.Identity)
		if perr != nil || ferr != nil {
			return retainRecord{}, errRetentionStore
		}
		out.kind, out.links = retainChild, []string{parent, file}
		out.protected = state.Phase() == domain.Prepared || state.Phase() == domain.OutcomeUnknown
	case header.Version == selfTestVersion && header.Kind == selfTestKind:
		state, derr := decodeSelfTest(raw)
		if derr != nil || state == nil {
			return retainRecord{}, errRetentionStore
		}
		identity = state.Binding().Identity
		if wantKey, err = selfTestKey(identity); err != nil {
			return retainRecord{}, errRetentionStore
		}
		out.protected = state.Phase() == domain.Prepared || state.Phase() == domain.OutcomeUnknown
		if marker, merr := selfTestMarkerKey(state.Binding()); merr == nil && exists(marker) {
			out.links = append(out.links, marker)
		}
	case header.Version == selfTestMarkerVersion && header.Kind == selfTestMarkerKind:
		marker, derr := decodeSelfTestMarker(raw)
		if derr != nil || marker == nil {
			return retainRecord{}, errRetentionStore
		}
		identity = marker.Binding().Identity
		if wantKey, err = selfTestMarkerKey(marker.Binding()); err != nil {
			return retainRecord{}, errRetentionStore
		}
		out.kind = retainChild
		out.protected = marker.Phase() != domain.SelfTestMarkerSettled
		if parent, perr := selfTestKey(identity); perr == nil && exists(parent) {
			out.links = append(out.links, parent)
		}
	case header.Version == 4 && header.Kind == "workspace_connector_process":
		scope, intent, derr := decodeProcess(raw)
		if derr != nil {
			return retainRecord{}, errRetentionStore
		}
		identity = processIdentity(scope, intent.OperationID)
		out.protected = true
	case (header.Version == 5 || header.Version == 6) && header.Kind == "workspace_connector_process_terminal":
		result, envelope, derr := decodeProcessTerminal(raw)
		if derr != nil || result == nil || envelope == nil {
			return retainRecord{}, errRetentionStore
		}
		identity = processIdentity(result.Scope, result.Intent.OperationID)
		out.protected = result.Intent.Seal.Write && !processTerminalGroupConfirmed(result)
		for _, stream := range []struct {
			name   string
			chunks []processOutputDigest
		}{{"stdout", envelope.Record.Stdout}, {"stderr", envelope.Record.Stderr}} {
			for _, chunk := range stream.chunks {
				out.links = append(out.links, processOutputKey(key, stream.name, chunk))
			}
		}
		if len(out.links) > 0 {
			out.kind = retainTerminal
		}
	case header.Version == 5 && header.Kind == "workspace_connector_process_output":
		var envelope processOutputEnvelope
		if decodeStrict(raw, &envelope) != nil || !validProcessParent(envelope.Record.Parent) {
			return retainRecord{}, errRetentionStore
		}
		// The chunk's own owner binding is the terminal's; the planner links
		// it there, and a chunk whose parent is absent aborts the plan.
		return retainRecord{kind: retainChunk, links: []string{envelope.Record.Parent}}, nil
	default:
		return retainRecord{}, errRetentionStore
	}
	if wantKey == "" {
		if wantKey, err = recordKey(identity); err != nil {
			return retainRecord{}, errRetentionStore
		}
	}
	if wantKey != key || identity.OwnerID != selection.OwnerID || identity.ProfileID != selection.ProfileID || identity.ComputerID != selection.ComputerID {
		return retainRecord{}, errRetentionStore
	}
	return out, nil
}
