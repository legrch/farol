package journal

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// StopClosure is positive evidence supplied by the original native owners.
// Go composition also checks ClosureOperationID/Digest against its own retained
// connector-close receipt, not just a desktop's claim that the process stopped.
type StopClosure struct {
	EffectID            string `json:"effectId"`
	BackendGeneration   string `json:"backendGeneration"`
	RuntimeID           string `json:"runtimeId"`
	LifecycleID         string `json:"lifecycleId"`
	StopRevision        string `json:"stopRevision"`
	PreparationRevision string `json:"preparationRevision"`
	ClosureOperationID  string `json:"closureOperationId"`
	ClosureDigest       string `json:"closureDigest"`
}

// StopSettingsPlan precedes the sole writer's conditional publication. A
// matching later document does not supply its original acknowledgement.
type StopSettingsPlan struct {
	EffectID            string `json:"effectId"`
	ExpectedRevision    string `json:"expectedRevision"`
	ExpectedDigest      string `json:"expectedDigest"`
	NextRevision        string `json:"nextRevision"`
	NextDigest          string `json:"nextDigest"`
	ComputerGeneration  string `json:"computerGeneration"`
	ConnectorGeneration string `json:"connectorGeneration"`
	ConsentDigest       string `json:"consentDigest"`
}

type StopSettingsReceipt struct {
	EffectID            string `json:"effectId"`
	Revision            string `json:"revision"`
	DocumentDigest      string `json:"documentDigest"`
	ComputerGeneration  string `json:"computerGeneration"`
	ConnectorGeneration string `json:"connectorGeneration"`
	ConsentDigest       string `json:"consentDigest"`
}

type StopCleanupReceipt struct {
	EffectID          string `json:"effectId"`
	BackendGeneration string `json:"backendGeneration"`
	RuntimeID         string `json:"runtimeId"`
	Digest            string `json:"digest"`
}

// This projection contains only previously acknowledged effects. Its protected
// publication/qualification and historical caller delivery are separate facts.
type StopCertificate struct {
	Request  StopRequest         `json:"request"`
	Closure  StopClosure         `json:"closure"`
	Settings StopSettingsReceipt `json:"settings"`
	Cleanup  StopCleanupReceipt  `json:"cleanup"`
}

func (e StopEntry) Certificate() (StopCertificate, error) {
	if !e.Valid() || e.Phase != StopComplete {
		return StopCertificate{}, domain.ErrStopRefused
	}
	return StopCertificate{Request: e.Request, Closure: *e.Closure, Settings: *e.SettingsAck, Cleanup: *e.CleanupAck}, nil
}
