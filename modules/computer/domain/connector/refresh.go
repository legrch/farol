package connector

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
)

// Refresh is one folder check the resume itself asked for, as the documents
// before and after it. The records are the whole saved Computer section, so
// that nothing the owner granted can move unseen.
type Refresh struct {
	Before       Restorable      `json:"before"`
	BeforeRecord json.RawMessage `json:"beforeRecord"`
	After        Restorable      `json:"after"`
	AfterRecord  json.RawMessage `json:"afterRecord"`
	WorkspaceID  string          `json:"workspaceId"`
	BuildID      string          `json:"buildId"`
}

// Own reports that exactly the resume's own write happened. A check under a new
// build may stale other folders' effective Shell authority; the settings owner
// then advances both generations and withdraws the old runtime. That single
// write is admitted while every grant and connector choice stays. A concurrent
// Stop, edit or second write moves the revision and wins over the resume.
func (r Refresh) Own() bool {
	before, after := r.Before.Settings, r.After.Settings
	delta := int64(after.Computer.Generation) - int64(before.Computer.Generation)
	verified := after.Computer.Verification
	if after.Revision != before.Revision+1 || delta != 0 && delta != 1 ||
		r.After.TaskRoute || r.After.PendingEdit || after.Uncertain() ||
		r.After.ComputerUnknown || r.After.ComputerReachable != Reachable ||
		verified == nil || verified.WorkspaceID == nil || *verified.WorkspaceID != r.WorkspaceID ||
		verified.BuildID != r.BuildID || verified.ConfigRevision != after.Computer.Generation ||
		!checked(after.Computer, r.WorkspaceID, r.BuildID) ||
		!sameGrants(r.BeforeRecord, r.AfterRecord) {
		return false
	}
	prior, current := before.Connector, after.Connector
	if !sameSelection(prior, current) || !proofKept(prior, current) {
		return false
	}
	if delta == 0 {
		return current.Generation == prior.Generation && same(current.Runtime, prior.Runtime) &&
			same(current.Challenge, prior.Challenge) && sameAttachment(current.Attachment, prior.Attachment)
	}
	moved := uint64(0)
	if prior.Runtime != nil {
		moved = 1
	}
	connect := after.Connect
	// A drained runtime, which holds no live proof, moves with the generation.
	if current.Runtime != nil && prior.Runtime != nil && prior.Runtime.State == RuntimeUnreachable && drained(before) {
		owed := *prior.Runtime
		owed.ComputerGeneration = after.Computer.Generation
		return current.Generation == prior.Generation && same(current.Runtime, &owed) &&
			current.Challenge == nil && current.Attachment == nil && reflect.DeepEqual(connect, before.Connect)
	}
	return current.Generation == prior.Generation+moved && current.Runtime == nil &&
		current.Challenge == nil && current.Attachment == nil && connect.Configured &&
		connect.Reachable == ReachabilityUnknown && connect.Verified == nil && connect.Unavailable == nil
}

// checked reports that the folder carries this build's check of the identity
// the owner approved, at the current generation.
func checked(computer Computer, workspaceID, buildID string) bool {
	at := slices.IndexFunc(computer.Workspaces, func(w Workspace) bool { return w.WorkspaceID == workspaceID })
	if at < 0 {
		return false
	}
	workspace := computer.Workspaces[at]
	check := workspace.AccessCheck
	return check != nil && check.BuildID == buildID && check.ComputerGeneration == computer.Generation &&
		workspace.RootIdentity != nil && check.RootIdentity == *workspace.RootIdentity
}

// sameSelection compares everything the owner chose for the connector.
func sameSelection(a, b Connector) bool {
	return a.Profile == b.Profile && same(a.TunnelID, b.TunnelID) && same(a.TunnelClient, b.TunnelClient) &&
		a.Credential == b.Credential && same(a.ChatGPTApp, b.ChatGPTApp) &&
		same(a.AppVerificationPending, b.AppVerificationPending)
}

// proofKept: the last verified proof is unchanged, except that the settings
// owner may move a live-only attachment into it.
func proofKept(prior, current Connector) bool {
	return sameAttachment(current.LastVerifiedAttachment, prior.LastVerifiedAttachment) ||
		prior.LastVerifiedAttachment == nil && prior.Attachment != nil && current.Attachment == nil &&
			sameAttachment(current.LastVerifiedAttachment, prior.Attachment)
}

// sameGrants compares two Computer sections without what a folder check renews:
// the generation and each folder's access check. An unreadable section never
// matches.
func sameGrants(a, b json.RawMessage) bool {
	x, okA := grants(a)
	y, okB := grants(b)
	return okA && okB && bytes.Equal(x, y)
}

func grants(record json.RawMessage) ([]byte, bool) {
	// Valid refuses anything after the record.
	if !json.Valid(record) {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(record))
	decoder.UseNumber()
	read, ok := unrepeated(decoder)
	computer, isObject := read.(map[string]any)
	if !ok || !isObject {
		return nil, false
	}
	delete(computer, "generation")
	workspaces, ok := computer["workspaces"].([]any)
	if !ok {
		return nil, false
	}
	for _, entry := range workspaces {
		workspace, ok := entry.(map[string]any)
		if !ok {
			return nil, false
		}
		delete(workspace, "accessCheck")
	}
	data, err := json.Marshal(computer)
	return data, err == nil
}

// unrepeated reads one value of a valid document and refuses an object that
// repeats a key: a map would keep the last one and hide the others.
func unrepeated(decoder *json.Decoder) (any, bool) {
	token, err := decoder.Token()
	if err != nil {
		return nil, false
	}
	var value any
	switch token {
	case json.Delim('{'):
		object := map[string]any{}
		for decoder.More() {
			key, err := decoder.Token()
			name, isName := key.(string)
			if _, repeated := object[name]; err != nil || !isName || repeated {
				return nil, false
			}
			member, ok := unrepeated(decoder)
			if !ok {
				return nil, false
			}
			object[name] = member
		}
		value = object
	case json.Delim('['):
		array := []any{}
		for decoder.More() {
			element, ok := unrepeated(decoder)
			if !ok {
				return nil, false
			}
			array = append(array, element)
		}
		value = array
	default:
		return token, true
	}
	// The closing delimiter.
	_, err = decoder.Token()
	return value, err == nil
}
