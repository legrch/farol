package operation

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// durable matches the journal's UTC millisecond precision, including after
// recovery has just retained an intent using the process clock.
func durable(record operation.Record) operation.Record {
	record.Created = record.Created.UTC().Truncate(time.Millisecond)
	record.Updated = record.Updated.UTC().Truncate(time.Millisecond)
	return record
}

// Only the shared journal describes Setup. Never hold the journal gate or
// admission lease across Computer's writer turn. A lost answer blocks the
// same write until a new process can recover from the durable document.
func (s *Service) observe(ctx context.Context, record operation.Record) error {
	record = durable(record)
	s.parts.Gate.Lock()
	if s.uncertain == record {
		err := s.unknownSave
		s.parts.Gate.Unlock()
		return err
	}
	if s.observing {
		s.parts.Gate.Unlock()
		return ErrUnconfirmed
	}
	s.observing = true
	partition := s.partition
	s.parts.Gate.Unlock()

	err := s.parts.SaveObservation(ctx, peer.Observation{
		State: string(record.Result.State), Code: record.Result.Code,
		Updated: record.Updated, Partition: partition,
	})

	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.observing = false
	if err == nil {
		return nil
	}
	switch failure.Of(err) {
	case failure.Refused, failure.Unavailable:
		return err
	}
	s.uncertain = record
	if own, classified := err.(*failure.Error); !classified || own.Kind() != failure.Unknown {
		err = failure.New(failure.Unknown, "SETTINGS_WRITE_FAILED")
	}
	s.unknownSave = err
	return err
}
