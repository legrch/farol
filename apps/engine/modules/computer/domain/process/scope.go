package process

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ReadScope is current constructor-only correlation. It contains no
// original operation identity. Different host/admission lifetimes are allowed;
// owner/profile/computer and the original physical workspace must still match.
type ReadScope struct {
	ConnectionID       string
	Host               connector.Host
	OwnerID            string
	ComputerID         string
	ComputerGeneration uint64
}

// Valid reports that every part of the scope is a bounded identifier or counter.
func (s ReadScope) Valid() bool {
	h := s.Host
	return h.Client.Valid() && (s.ConnectionID == "" || Identifier(s.ConnectionID)) && Identifier(s.OwnerID) && Identifier(s.ComputerID) && Identifier(h.ProfileID) &&
		Identifier(h.BackendGeneration) && len(h.BackendGeneration) <= 120 &&
		Identifier(h.BuildID) && len(h.BuildID) <= 120 && Identifier(h.RuntimeID) && len(h.RuntimeID) <= 120 &&
		digest.Valid(h.LaunchDigest) && h.ConnectorGeneration > 0 && s.ComputerGeneration <= 9007199254740991
}

// Valid reports that the scope of one call can be recorded.
func (s ConnectorScope) Valid() bool {
	read := ReadScope{
		ConnectionID:       s.ConnectionID,
		Host:               s.Host,
		OwnerID:            s.OwnerID,
		ComputerID:         s.ComputerID,
		ComputerGeneration: s.ComputerGeneration,
	}
	return read.Valid() && Identifier(s.CallID) && len(s.CallID) <= 120
}

// Readable reports why a READ lifetime, its scope and the binding of its lease,
// may not read what s started.
func (s ConnectorScope) Readable(read ReadScope, binding authority.Binding) error {
	if read.Host.Client != s.Host.Client || !s.BelongsTo(read.ConnectionID) {
		return &domain.ProcessFailure{Code: "PROCESS_RESULT_UNAVAILABLE"}
	}
	if read.OwnerID != s.OwnerID || binding.OwnerID != s.OwnerID {
		return authority.Fail("AUTHORITY_OWNER_MISMATCH", "task-grant")
	}
	if read.Host.ProfileID != s.Host.ProfileID || read.ComputerID != s.ComputerID {
		return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
	}
	if !Identifier(binding.SessionID) || !Identifier(binding.TaskID) || !Identifier(binding.ParticipantID) || !Identifier(binding.TurnID) || binding.TaskEpoch > 9007199254740991 {
		return &domain.ProcessFailure{Code: "PROCESS_INPUT_INVALID"}
	}
	return nil
}
