// Package slotbinding exposes one bounded publication, without updater state.
package slotbinding

import (
	"context"

	"github.com/legrch/farol/modules/release/app/port"
)

type Service struct{ publisher port.SlotBindingPublisher }

func New(publisher port.SlotBindingPublisher) *Service { return &Service{publisher: publisher} }

type PublishCommand struct{ Bytes []byte }
type PublishResult struct{ Result port.SlotBindingResult }

func (s *Service) Publish(ctx context.Context, command PublishCommand) (*PublishResult, error) {
	refused := func(code string) (*PublishResult, error) {
		return &PublishResult{Result: port.SlotBindingResult{Decision: port.SlotBindingRefused, Code: code}}, nil
	}
	if len(command.Bytes) < 1 || len(command.Bytes) > 8192 {
		return refused("slot_binding_invalid")
	}
	if ctx.Err() != nil {
		return refused("slot_binding_cancelled")
	}
	if s.publisher == nil {
		return refused("slot_binding_unavailable")
	}
	result, err := s.publisher.Publish(ctx, append([]byte(nil), command.Bytes...))
	// An unclassified port failure can conceal publication. It is never a refusal.
	if err != nil || (result.Decision != port.SlotBindingConfirmed && result.Decision != port.SlotBindingRefused && result.Decision != port.SlotBindingUnknown) {
		result = port.SlotBindingResult{Decision: port.SlotBindingUnknown, Code: "slot_binding_publication_unconfirmed"}
	}
	return &PublishResult{Result: result}, err
}
