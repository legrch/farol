// Package slot exposes one bounded publication, without updater state.
package slot

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/store"
)

type Service struct{ publisher store.SlotBindingPublisher }

func New(publisher store.SlotBindingPublisher) *Service { return &Service{publisher: publisher} }

type PublishCommand struct{ Bytes []byte }
type PublishResult struct{ Result store.SlotBindingResult }

func (s *Service) Publish(ctx context.Context, command PublishCommand) (*PublishResult, error) {
	refused := func(code string) (*PublishResult, error) {
		return &PublishResult{Result: store.SlotBindingResult{Decision: store.SlotBindingRefused, Code: code}}, nil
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
	if err != nil || (result.Decision != store.SlotBindingConfirmed && result.Decision != store.SlotBindingRefused && result.Decision != store.SlotBindingUnknown) {
		result = store.SlotBindingResult{Decision: store.SlotBindingUnknown, Code: "slot_binding_publication_unconfirmed"}
	}
	return &PublishResult{Result: result}, err
}
