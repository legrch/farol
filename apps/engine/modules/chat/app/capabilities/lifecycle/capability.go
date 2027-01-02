// Package lifecycle owns ordinary Chat's live queue and admitted route handles.
// Native/browser/journal adapters are injected; there is no delegated task engine.
package lifecycle

import (
	"context"
	"math"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type Deps struct {
	Gate    owner.Gate
	Journal repoport.Journal
	// Browser is optional for admission-only assembly. Any browser assembly also
	// requires Results, so an effective Send never lacks terminal retention.
	// A missing capability refuses BEFORE withdrawal, persistence or any effect.
	Browser clientport.Browser
	Results repoport.DurableResults
	// Trusted composition pins the accepted retention byte budget before admission.
	ResultBytesLimit int
	// Codec writes the frames and intents of conversations. Every browser
	// assembly requires it.
	Codec repoport.LifecycleCodec
}

type Capability struct {
	scope             journal.Scope
	root              journal.Root
	frozen            bool
	retiring          bool
	retired           *retirementProof
	deps              Deps
	queue             *turn.Queue
	handles           map[string]*handle
	revision          uint64
	fence             uint64
	pending           *mutation
	unknown           bool
	usedVerifications map[string]bool
	providerOwners    map[string]turn.TurnBinding
}

var (
	_ capabilityport.Conversations = (*Capability)(nil)
	_ capabilityport.ReadTurns     = (*Capability)(nil)
)

// New claims one fresh empty journal before exposing a live owner. It does not
// restore admission from durable history. Trusted boot supplies the incarnation
// and real ports. A refused/unknown claim is not retried and returns no owner.
func New(ctx context.Context, scope journal.Scope, deps Deps) (*Capability, error) {
	if ctx == nil || deps.Gate == nil || deps.Journal == nil {
		return nil, domain.ErrLifecycleInvalid
	}
	if ctx.Err() != nil {
		return nil, domain.ErrLifecycleCancelled
	}
	if (deps.Browser != nil && (deps.Results == nil || deps.Codec == nil)) || (deps.Results != nil && deps.ResultBytesLimit < 1) {
		return nil, domain.ErrLifecycleInvalid
	}
	queue, err := turn.NewQueue(scope.ProfileID, scope.BackendGeneration)
	if err != nil {
		return nil, err
	}
	head, err := deps.Journal.OpenJournal(ctx, scope)
	if err != nil || head == nil || head.Scope != scope || head.Revision != 0 {
		return nil, domain.ErrLifecycleUnsettled
	}
	if ctx.Err() != nil {
		return nil, domain.ErrLifecycleCancelled
	}
	return &Capability{
		scope:             scope,
		root:              head.Root,
		deps:              deps,
		queue:             queue,
		handles:           make(map[string]*handle),
		usedVerifications: make(map[string]bool),
		providerOwners:    make(map[string]turn.TurnBinding),
	}, nil
}

// The first text serving subset has explicit bounds, with no invented usage or
// tools. A connector selection proves binding only, not a tool execution round.
const promptBytesLimit = 8192

const OutputBytesLimit = 8192

func (s *Capability) available(ctx context.Context) error {
	if err := s.settlementAvailable(ctx); err != nil {
		return err
	}
	if s.frozen {
		return domain.ErrLifecycleFrozen
	}
	return nil
}

func (s *Capability) settlementAvailable(ctx context.Context) error {
	if ctx.Err() != nil {
		return domain.ErrLifecycleCancelled
	}
	if s.unknown || s.revision == math.MaxUint64 || s.fence == math.MaxUint64 {
		s.unknown = true
		return domain.ErrLifecycleUnsettled
	}
	if s.pending != nil || s.retiring {
		return domain.ErrLifecycleBusy
	}
	if s.retired != nil {
		return domain.ErrLifecycleFrozen
	}
	return nil
}

func (s *Capability) intentDigest(binding turn.TurnBinding, target conversation.Target, prompt string) (string, error) {
	if s.deps.Codec == nil {
		return "", domain.ErrLifecycleUnavailable
	}
	bytes, err := s.deps.Codec.EncodeTurnIntent(repoport.EncodeTurnIntentParams{
		Binding: binding,
		Target:  target,
		Prompt:  prompt,
	})
	if err != nil {
		return "", domain.ErrLifecycleInvalid
	}
	return hexdigest.Of(bytes), nil
}
