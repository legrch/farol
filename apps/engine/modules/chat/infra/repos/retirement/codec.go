// Package retirement keeps the journal and the handoff receipt byte-compatible.
package retirement

import (
	"bytes"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Write preserves the original retirement format in both repositories.
type Write journal.RetirementWrite

type writeRecord struct {
	Scope            journal.Scope
	Root             journal.Root
	PreviousRevision uint64
	Revision         uint64
	Turns            []turnRecord
}

// The journal digest covers field order and the absence of an empty publication.
// Converting the whole turn in both directions makes a new domain field a compile error.
type turnRecord struct {
	Binding              turn.TurnBinding
	Snapshot             turn.Snapshot
	AcknowledgedRevision uint64
	SettledRevision      uint64
	ReleasedRevision     uint64
	Quiescence           turn.QuiescenceEvidence
	Disposal             turn.DisposalEvidence
	ResultPublication    journal.ResultPublication `json:",omitzero"`
}

func (w Write) MarshalJSON() ([]byte, error) {
	stored := writeRecord{
		Scope:            w.Scope,
		Root:             w.Root,
		PreviousRevision: w.PreviousRevision,
		Revision:         w.Revision,
	}
	if w.Turns != nil {
		stored.Turns = make([]turnRecord, len(w.Turns))
	}
	for n, value := range w.Turns {
		stored.Turns[n] = turnRecord(value)
	}
	return json.Marshal(stored)
}

func (w *Write) UnmarshalJSON(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var stored writeRecord
	if err := decoder.Decode(&stored); err != nil {
		return err
	}
	*w = Write{
		Scope:            stored.Scope,
		Root:             stored.Root,
		PreviousRevision: stored.PreviousRevision,
		Revision:         stored.Revision,
	}
	if stored.Turns != nil {
		w.Turns = make([]journal.RetirementTurn, len(stored.Turns))
	}
	for n, value := range stored.Turns {
		w.Turns[n] = journal.RetirementTurn(value)
	}
	return nil
}
