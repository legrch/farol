package document

import (
	"bytes"
	"encoding/json"
	"strconv"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// The self-test of the connector is gone and nothing writes its records. Journals
// written before still hold them, and an unknown kind refuses a whole start, so
// these five kinds stay recognised, each from the one version it was written as:
//
//	workspace_owner_selftest_scratch       7
//	workspace_owner_selftest_cleanup       8
//	workspace_owner_selftest_file_cleanup  9
//	workspace_owner_selftest_run           10
//	workspace_owner_selftest_marker        11
//
// One is read only as far as telling it from a damaged record: its canonical
// envelope and the key its identity gives it. It is counted in no result, blocks
// nothing and is never executed, rewritten or deleted. A scratch record lies
// under the key of an ordinary owner edit, so its operation ID stays used.
const scratchVersion = 7
const scratchKind = "workspace_owner_selftest_scratch"

// ScratchEnvelope is how a scratch record starts.
var ScratchEnvelope = []byte(`{"schemaVersion":7,`)

// The places a retired record may name its identity in. The cleanups name that of
// the creation they cleaned up.
const (
	ownIdentity = iota
	creationIdentity
	creationRecordIdentity
)

// retiredKinds names each retired version's kind, the namespace of its keys and
// the one place its identity stands in.
var retiredKinds = map[uint8]struct {
	kind      string
	namespace string
	place     int
}{
	scratchVersion: {scratchKind, "owner-settings-v2", ownIdentity},
	8:              {"workspace_owner_selftest_cleanup", "owner-selftest-cleanup-v1", creationIdentity},
	9:              {"workspace_owner_selftest_file_cleanup", "owner-selftest-cleanup-v1", creationRecordIdentity},
	10:             {"workspace_owner_selftest_run", "owner-selftest-run-v1", ownIdentity},
	11:             {"workspace_owner_selftest_marker", "owner-selftest-marker-v1", ownIdentity},
}

func Retired(version uint8, kind string) bool {
	known, ok := retiredKinds[version]
	return ok && known.kind == kind
}

// DecodeRetired returns a retired record's identity, the key it must be under
// and its body.
func DecodeRetired(raw []byte) (mutation.Identity, string, json.RawMessage, error) {
	corrupt := func() (mutation.Identity, string, json.RawMessage, error) {
		return mutation.Identity{}, "", nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_CORRUPT")
	}
	var e struct {
		Version uint8           `json:"schemaVersion"`
		Kind    string          `json:"kind"`
		Record  json.RawMessage `json:"record"`
	}
	if len(raw) == 0 || len(raw) > MaxRecordBytes || !utf8.Valid(raw) || DecodeStrict(raw, &e) != nil || !Retired(e.Version, e.Kind) {
		return corrupt()
	}
	line := bytes.NewBufferString(`{"schemaVersion":` + strconv.Itoa(int(e.Version)) + `,"kind":` + quoteJS(e.Kind) + `,"record":`)
	if json.Compact(line, e.Record) != nil || !bytes.Equal(append(line.Bytes(), "}\n"...), raw) {
		return corrupt()
	}
	var named struct {
		Identity         *ownerIdentity `json:"identity"`
		CreationIdentity *ownerIdentity `json:"creationIdentity"`
		Creation         struct {
			Record struct {
				Identity *ownerIdentity `json:"identity"`
			} `json:"record"`
		} `json:"creation"`
	}
	if json.Unmarshal(e.Record, &named) != nil {
		return corrupt()
	}
	places := [...]*ownerIdentity{
		ownIdentity:            named.Identity,
		creationIdentity:       named.CreationIdentity,
		creationRecordIdentity: named.Creation.Record.Identity,
	}
	i := places[retiredKinds[e.Version].place]
	for place, found := range places {
		if (found != nil) != (place == retiredKinds[e.Version].place) {
			return corrupt()
		}
	}
	identity := mutation.Identity{
		Scope:       i.Scope,
		OperationID: i.OperationID,
		OwnerID:     i.OwnerID,
		ProfileID:   i.ProfileID,
		ComputerID:  i.ComputerID,
	}
	if identity.Scope != mutation.ScopeOwnerSettings || !mutation.ValidIdentity(identity) {
		return corrupt()
	}
	return identity, digest.Of([]byte(`["`+retiredKinds[e.Version].namespace+`",`+quoteJS(i.OperationID)+","+quoteJS(i.OwnerID)+","+quoteJS(i.ProfileID)+","+quoteJS(i.ComputerID)+"]")) + ".json", e.Record, nil
}

// usedScratch is a scratch record as the journal answers for its key: a prepared
// edit of the scratch folder, which no request matches.
func usedScratch(raw []byte) (*mutation.State, error) {
	identity, _, body, err := DecodeRetired(raw)
	if err != nil {
		return nil, err
	}
	var r struct {
		ComputerGeneration uint64 `json:"computerGeneration"`
		WorkspaceID        string `json:"workspaceId"`
		RelativePath       string `json:"relativePath"`
		RequestDigest      string `json:"requestDigest"`
	}
	if json.Unmarshal(body, &r) != nil {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_CORRUPT")
	}
	state, err := mutation.NewPrepared(mutation.Binding{
		Identity:           identity,
		ComputerGeneration: r.ComputerGeneration,
		WorkspaceID:        r.WorkspaceID,
		RelativePath:       r.RelativePath,
		RequestDigest:      r.RequestDigest,
	})
	if err != nil {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_CORRUPT")
	}
	return state, nil
}
