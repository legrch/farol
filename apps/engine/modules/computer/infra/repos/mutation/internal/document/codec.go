// Package document is the form of the records of the mutation journal and of
// their keys. It reads and spells bytes, and touches no disk.
package document

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/pkg/ipc"
)

const MaxRecordBytes = 64 * 1024

// Field order, nullable fields, receipt vocabulary and newline are those of the
// former TypeScript store's schemaVersion=1 JSON.stringify format.
type taskIdentity struct {
	OperationID   string `json:"operationId"`
	OwnerID       string `json:"ownerId"`
	SessionID     string `json:"sessionId"`
	TaskID        string `json:"taskId"`
	TaskEpoch     uint64 `json:"taskEpoch"`
	ParticipantID string `json:"participantId"`
}
type receipt struct {
	Kind         string        `json:"kind"`
	Operation    mutation.Kind `json:"operation"`
	RelativePath string        `json:"relativePath"`
	Bytes        uint64        `json:"bytes"`
	Replacements uint32        `json:"replacements"`
	BeforeSHA256 *string       `json:"beforeSha256"`
	AfterSHA256  string        `json:"afterSha256"`
}
type outcome struct {
	Receipt *receipt `json:"receipt,omitempty"`
	Code    string   `json:"code,omitempty"`
	Source  string   `json:"source,omitempty"`
}
type record struct {
	Identity      taskIdentity   `json:"identity"`
	WorkspaceID   string         `json:"workspaceId"`
	RequestDigest string         `json:"requestDigest"`
	Phase         mutation.Phase `json:"phase"`
	Outcome       *outcome       `json:"outcome"`
}
type envelope struct {
	Version uint8  `json:"schemaVersion"`
	Kind    string `json:"kind"`
	Record  record `json:"record"`
}

// Owner Settings has its own strict v2 shape. Task fields are deliberately
// absent; generation binds the result but is never part of the journal key.
type ownerIdentity struct {
	Scope       string `json:"scope"`
	OperationID string `json:"operationId"`
	OwnerID     string `json:"ownerId"`
	ProfileID   string `json:"profileId"`
	ComputerID  string `json:"computerId"`
}
type ownerRecord struct {
	Identity           ownerIdentity  `json:"identity"`
	ComputerGeneration uint64         `json:"computerGeneration"`
	WorkspaceID        string         `json:"workspaceId"`
	RelativePath       string         `json:"relativePath"`
	RequestDigest      string         `json:"requestDigest"`
	Phase              mutation.Phase `json:"phase"`
	Outcome            *outcome       `json:"outcome"`
}
type ownerEnvelope struct {
	Version uint8       `json:"schemaVersion"`
	Kind    string      `json:"kind"`
	Record  ownerRecord `json:"record"`
}

// Connector v3 shares this repository and its uncertainty fences. Original
// execution IDs remain immutable record data; they cannot create another key.
type connectorOrigin struct {
	Client              string        `json:"client,omitempty"`
	BuildID             string        `json:"buildId"`
	BackendGeneration   string        `json:"backendGeneration"`
	RuntimeID           string        `json:"runtimeId"`
	ConnectorGeneration string        `json:"connectorGeneration"`
	SessionID           string        `json:"sessionId"`
	TaskID              string        `json:"taskId"`
	ParticipantID       string        `json:"participantId"`
	TurnID              string        `json:"turnId"`
	CallID              string        `json:"callId"`
	TaskEpoch           uint64        `json:"taskEpoch"`
	Generation          uint64        `json:"generation"`
	Operation           mutation.Kind `json:"operation"`
}
type connectorRecord struct {
	Identity           ownerIdentity   `json:"identity"`
	ComputerGeneration uint64          `json:"computerGeneration"`
	WorkspaceID        string          `json:"workspaceId"`
	RelativePath       string          `json:"relativePath"`
	Origin             connectorOrigin `json:"origin"`
	RequestDigest      string          `json:"requestDigest"`
	Phase              mutation.Phase  `json:"phase"`
	Outcome            *outcome        `json:"outcome"`
}
type connectorEnvelope struct {
	Version uint8           `json:"schemaVersion"`
	Kind    string          `json:"kind"`
	Record  connectorRecord `json:"record"`
}

func toConnector(o mutation.ConnectorOrigin) connectorOrigin {
	return connectorOrigin{o.Client.Stored(), o.BuildID, o.BackendGeneration, o.RuntimeID, strconv.FormatUint(o.ConnectorGeneration, 10), o.SessionID, o.TaskID, o.ParticipantID, o.TurnID, o.CallID, o.TaskEpoch, o.Generation, o.Operation}
}
func (o connectorOrigin) domain() mutation.ConnectorOrigin {
	owner, ok := identity.StoredClient(o.Client)
	if !ok {
		return mutation.ConnectorOrigin{}
	}
	generation, err := strconv.ParseUint(o.ConnectorGeneration, 10, 64)
	if err != nil {
		return mutation.ConnectorOrigin{}
	}
	return mutation.ConnectorOrigin{
		Client:              owner,
		BuildID:             o.BuildID,
		BackendGeneration:   o.BackendGeneration,
		RuntimeID:           o.RuntimeID,
		ConnectorGeneration: generation,
		SessionID:           o.SessionID,
		TaskID:              o.TaskID,
		ParticipantID:       o.ParticipantID,
		TurnID:              o.TurnID,
		CallID:              o.CallID,
		TaskEpoch:           o.TaskEpoch,
		Generation:          o.Generation,
		Operation:           o.Operation,
	}
}

func toIdentity(i mutation.Identity) taskIdentity {
	return taskIdentity{i.OperationID, i.OwnerID, i.SessionID, i.TaskID, i.TaskEpoch, i.ParticipantID}
}
func (i taskIdentity) domain() mutation.Identity {
	return mutation.Identity{
		OperationID:   i.OperationID,
		OwnerID:       i.OwnerID,
		SessionID:     i.SessionID,
		TaskID:        i.TaskID,
		TaskEpoch:     i.TaskEpoch,
		ParticipantID: i.ParticipantID,
	}
}

// quoteJS is JSON.stringify of a string; an identity is valid UTF-8.
func quoteJS(text string) string {
	return string(codec.Quote(nil, text))
}

func RecordKey(i mutation.Identity) (string, error) {
	if !mutation.ValidIdentity(i) {
		return "", fault.NewFailure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	raw := "[" + quoteJS(i.OperationID) + "," + quoteJS(i.OwnerID) + "," + quoteJS(i.SessionID) + "," + quoteJS(i.TaskID) + "," + strconv.FormatUint(i.TaskEpoch, 10) + "," + quoteJS(i.ParticipantID) + "]"
	if i.Scope == mutation.ScopeOwnerSettings {
		raw = `["owner-settings-v2",` + quoteJS(i.OperationID) + "," + quoteJS(i.OwnerID) + "," + quoteJS(i.ProfileID) + "," + quoteJS(i.ComputerID) + "]"
	}
	if i.Scope == mutation.ScopeConnector {
		raw = `["external-connector-v3",` + quoteJS(i.OperationID) + "," + quoteJS(i.OwnerID) + "," + quoteJS(i.ProfileID) + "," + quoteJS(i.ComputerID) + "]"
	}
	return digest.Of([]byte(raw)) + ".json", nil
}

// notKeptCode is a refusal that the release before this one does not read.
const notKeptCode = "WORKSPACE_METADATA_NOT_KEPT"

// Durable is state as its record holds it. A release that does not know a code
// refuses to start over the record that has it, and a rollback lands on such a
// release: so this one saves the refusal that release reads, while the answer
// in memory keeps the exact code. The next release saves the code itself.
func Durable(state *mutation.State) (*mutation.State, error) {
	if state == nil || state.Failure() == nil || state.Failure().Code != notKeptCode {
		return state, nil
	}
	refused := *state.Failure()
	refused.Code = "WORKSPACE_PATH_REFUSED"
	out, err := mutation.Rehydrate(state.Binding(), state.Phase(), nil, &refused)
	if err != nil {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	return out, nil
}

func v1Failure(f mutation.Failure) bool {
	if f.Code == "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		return f.Source == "native-workspace" || f.Source == "operation-store"
	}
	code := mutation.NativeCode(f.Code) && f.Code != notKeptCode
	switch f.Code {
	case "AUTHORITY_OWNER_MISMATCH", "AUTHORITY_TASK_MISMATCH", "AUTHORITY_COMPUTER_MISMATCH", "AUTHORITY_EXPIRED", "AUTHORITY_INFLATION_DENIED", "AUTHORITY_CAPABILITY_DENIED", "AUTHORITY_PATH_DENIED", "AUTHORITY_NETWORK_DENIED", "AUTHORITY_COMMAND_DENIED", "AUTHORITY_MUTATION_OWNERSHIP_DENIED":
		code = true
	}
	source := false
	switch f.Source {
	case "native-workspace", "operation-store", "computer-approval", "task-admission", "task-grant", "owner-restriction", "role", "computer-policy", "native-host":
		source = true
	}
	return code && source
}
func Encode(state *mutation.State) ([]byte, error) {
	if state == nil {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	b := state.Binding()
	if _, err := mutation.Rehydrate(b, state.Phase(), state.Receipt(), state.Failure()); err != nil {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	r := record{
		Identity:      toIdentity(b.Identity),
		WorkspaceID:   b.WorkspaceID,
		RequestDigest: b.RequestDigest,
		Phase:         state.Phase(),
	}
	if v := state.Receipt(); v != nil {
		r.Outcome = &outcome{Receipt: &receipt{
			Kind:         "workspace.mutation",
			Operation:    v.Operation,
			RelativePath: v.RelativePath,
			Bytes:        v.Bytes,
			Replacements: v.Replacements,
			BeforeSHA256: v.BeforeSHA256,
			AfterSHA256:  v.AfterSHA256,
		}}
	}
	if f := state.Failure(); f != nil {
		// v1 cannot encode the newer Go-only authority-store errors. Refuse storage
		// instead of widening its enum or converting a known fact into another fact.
		if b.Identity.Scope == "" && !v1Failure(*f) {
			return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_INVALID")
		}
		r.Outcome = &outcome{
			Code:   f.Code,
			Source: f.Source,
		}
	}
	var value any = envelope{
		Version: 1,
		Kind:    "workspace_mutation",
		Record:  r,
	}
	if i := b.Identity; i.Scope == mutation.ScopeOwnerSettings {
		// Rehydrate above enforces the bounded classified domain failure vocabulary
		// for v2, including authority-store. No diagnostic field is persisted.
		value = ownerEnvelope{
			Version: 2,
			Kind:    "workspace_owner_mutation",
			Record: ownerRecord{
				Identity: ownerIdentity{
					Scope:       i.Scope,
					OperationID: i.OperationID,
					OwnerID:     i.OwnerID,
					ProfileID:   i.ProfileID,
					ComputerID:  i.ComputerID,
				},
				ComputerGeneration: b.ComputerGeneration,
				WorkspaceID:        b.WorkspaceID,
				RelativePath:       b.RelativePath,
				RequestDigest:      b.RequestDigest,
				Phase:              r.Phase,
				Outcome:            r.Outcome,
			},
		}
	}
	if i := b.Identity; i.Scope == mutation.ScopeConnector {
		value = connectorEnvelope{
			Version: 3,
			Kind:    "workspace_connector_mutation",
			Record: connectorRecord{
				Identity: ownerIdentity{
					Scope:       i.Scope,
					OperationID: i.OperationID,
					OwnerID:     i.OwnerID,
					ProfileID:   i.ProfileID,
					ComputerID:  i.ComputerID,
				},
				ComputerGeneration: b.ComputerGeneration,
				WorkspaceID:        b.WorkspaceID,
				RelativePath:       b.RelativePath,
				Origin:             toConnector(b.Connector),
				RequestDigest:      b.RequestDigest,
				Phase:              r.Phase,
				Outcome:            r.Outcome,
			},
		}
	}
	raw, err := spell(value)
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxRecordBytes {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_OVERSIZED")
	}
	return raw, nil
}

// spell is the line a record is stored as: JSON.stringify of it and a newline.
func spell(value any) ([]byte, error) {
	raw, err := ipc.Stringify(value)
	if err != nil {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	return append(raw, '\n'), nil
}
func DecodeStrict(raw []byte, value any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(value); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return fault.NewFailure("WORKSPACE_MUTATION_STATE_CORRUPT")
	}
	return nil
}

// Declared is the schema version and kind a record's line starts with, zero and
// empty for any other start. It decodes nothing: the caller's decoder for that
// kind requires the whole canonical line, so a line that says its kind any other
// way is refused.
func Declared(raw []byte) (uint8, string) {
	rest, ok := bytes.CutPrefix(raw, []byte(`{"schemaVersion":`))
	number, rest, found := bytes.Cut(rest, []byte(`,"kind":"`))
	name, _, closed := bytes.Cut(rest, []byte(`"`))
	version, err := strconv.ParseUint(string(number), 10, 8)
	if !ok || !found || !closed || err != nil {
		return 0, ""
	}
	return uint8(version), string(name)
}
func Decode(raw []byte) (*mutation.State, error) {
	corrupt := func() (*mutation.State, error) { return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_CORRUPT") }
	if len(raw) == 0 || len(raw) > MaxRecordBytes || !utf8.Valid(raw) {
		return corrupt()
	}
	var b mutation.Binding
	var phase mutation.Phase
	var result *outcome
	switch version, kind := Declared(raw); {
	case version == scratchVersion && kind == scratchKind:
		return usedScratch(raw)
	case version == 1 && kind == "workspace_mutation":
		var e envelope
		if DecodeStrict(raw, &e) != nil {
			return corrupt()
		}
		r := e.Record
		b = mutation.Binding{
			Identity:      r.Identity.domain(),
			WorkspaceID:   r.WorkspaceID,
			RequestDigest: r.RequestDigest,
		}
		phase, result = r.Phase, r.Outcome
	case version == 2 && kind == "workspace_owner_mutation":
		var e ownerEnvelope
		if DecodeStrict(raw, &e) != nil || e.Record.Identity.Scope != mutation.ScopeOwnerSettings {
			return corrupt()
		}
		r, i := e.Record, e.Record.Identity
		b = mutation.Binding{
			Identity: mutation.Identity{
				Scope:       i.Scope,
				OperationID: i.OperationID,
				OwnerID:     i.OwnerID,
				ProfileID:   i.ProfileID,
				ComputerID:  i.ComputerID,
			},
			ComputerGeneration: r.ComputerGeneration,
			WorkspaceID:        r.WorkspaceID,
			RelativePath:       r.RelativePath,
			RequestDigest:      r.RequestDigest,
		}
		phase, result = r.Phase, r.Outcome
	case version == 3 && kind == "workspace_connector_mutation":
		var e connectorEnvelope
		if DecodeStrict(raw, &e) != nil || e.Record.Identity.Scope != mutation.ScopeConnector {
			return corrupt()
		}
		r, i := e.Record, e.Record.Identity
		b = mutation.Binding{
			Identity: mutation.Identity{
				Scope:       i.Scope,
				OperationID: i.OperationID,
				OwnerID:     i.OwnerID,
				ProfileID:   i.ProfileID,
				ComputerID:  i.ComputerID,
			},
			ComputerGeneration: r.ComputerGeneration,
			WorkspaceID:        r.WorkspaceID,
			RelativePath:       r.RelativePath,
			Connector:          r.Origin.domain(),
			RequestDigest:      r.RequestDigest,
		}
		phase, result = r.Phase, r.Outcome
	default:
		return corrupt()
	}
	var rec *mutation.Receipt
	var f *mutation.Failure
	if result != nil {
		if result.Receipt != nil {
			v := result.Receipt
			if v.Kind != "workspace.mutation" || result.Code != "" || result.Source != "" {
				return corrupt()
			}
			rec = &mutation.Receipt{
				Operation:    v.Operation,
				RelativePath: v.RelativePath,
				Bytes:        v.Bytes,
				Replacements: v.Replacements,
				BeforeSHA256: v.BeforeSHA256,
				AfterSHA256:  v.AfterSHA256,
			}
		} else {
			f = &mutation.Failure{
				Code:   result.Code,
				Source: result.Source,
			}
		}
	}
	state, err := mutation.Rehydrate(b, phase, rec, f)
	if err != nil {
		return corrupt()
	}
	canonical, err := Encode(state)
	// Strict canonical bytes only. No conversion of alternate numbers, duplicate keys,
	// malformed surrogates, unknown/missing fields, whitespace or historical formats.
	if err != nil || !bytes.Equal(canonical, raw) {
		return corrupt()
	}
	return state, nil
}
