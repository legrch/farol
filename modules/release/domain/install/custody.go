package install

import "encoding/json"

// The custody record phases. A pending record is the durable intent before the
// one namespace effect; only completed and refused admit a later attempt.
const (
	PhasePending   = "pending"
	PhaseRefused   = "refused"
	PhaseCompleted = "completed"
)

// Schema is the custody record schema this command writes.
const Schema = "farol.bootstrap-install/2"

// Slot is the only installation slot the command places.
const Slot = "/Applications/Farol.app"

// Record is the installer custody record. Its JSON field order is the
// persisted byte order.
type Record struct {
	Schema    string          `json:"schema"`
	ID        string          `json:"id"`
	Phase     string          `json:"phase"`
	Version   string          `json:"version"`
	BuildID   string          `json:"buildId"`
	Digest    string          `json:"digest"`
	Installed string          `json:"installed,omitempty"`
	Profile   string          `json:"profile,omitempty"`
	Manifest  json.RawMessage `json:"manifest,omitempty"`
}

// Encode is the record's compact JSON, at most 4096 bytes.
func Encode(r Record) ([]byte, error) {
	b, err := json.Marshal(r)
	if err != nil || len(b) > 4096 {
		return nil, New(CustodyUnavailable)
	}
	return b, nil
}

// AdmitPrevious admits a new attempt after a previous record only when that
// record is a consistent completed or refused one. A pending or unreadable
// record leaves the previous outcome unknown and blocks every new attempt.
func AdmitPrevious(b []byte) error {
	var r Record
	if json.Unmarshal(b, &r) != nil || (r.Schema != "farol.bootstrap-install/1" && r.Schema != Schema) || r.Phase != PhaseCompleted && r.Phase != PhaseRefused {
		return New(PreviousOutcomeUnknown)
	}
	if r.Schema == Schema {
		if _, ok := object(b, []string{"schema", "id", "phase", "version", "buildId", "digest", "installed", "profile", "manifest"}, nil); !ok || !HexString(r.ID, 32) || r.Installed != Slot || r.Profile == "" {
			return New(PreviousOutcomeUnknown)
		}
		values, valid := ManifestValues(r.Manifest, false)
		if !valid || values["version"] != r.Version || values["buildId"] != r.BuildID || values["artifactSha256"] != r.Digest {
			return New(PreviousOutcomeUnknown)
		}
	}
	return nil
}
