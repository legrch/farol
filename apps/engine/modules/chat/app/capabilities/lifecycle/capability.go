// Package lifecycle owns ordinary Chat's live queue and admitted route handles.
// Native/browser/journal adapters are injected; there is no delegated task engine.
package lifecycle

import (
	"context"
	"math"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type Dependencies struct {
	Gate    domainowner.Gate
	Journal repo.Journal
	// Browser is optional for admission-only assembly. Any browser assembly also
	// requires Results, so an effective Send never lacks terminal retention.
	// A missing capability refuses BEFORE withdrawal, persistence or any effect.
	Browser client.Browser
	Results store.DurableResults
	// Trusted composition pins the accepted retention byte budget before admission.
	ResultBytesLimit int
	IntentDigests    client.IntentDigester
	// Codec writes the frames and intents of conversations. Every browser
	// assembly requires it.
	Codec capability.LifecycleCodec
}

type Capability struct {
	scope             journal.Scope
	root              journal.Root
	frozen, retiring  bool
	retired           *retirementProof
	deps              Dependencies
	queue             *turn.Queue
	handles           map[string]*handle
	revision, fence   uint64
	pending           *mutation
	unknown           bool
	usedVerifications map[string]bool
	providerOwners    map[string]turn.TurnBinding
}

var (
	_ capability.Conversations = (*Capability)(nil)
	_ capability.ReadTurns     = (*Capability)(nil)
)

// New claims one fresh empty journal before exposing a live owner. It does not
// restore admission from durable history. Trusted boot supplies the incarnation
// and real ports. A refused/unknown claim is not retried and returns no owner.
func New(ctx context.Context, scope journal.Scope, deps Dependencies) (*Capability, error) {
	if ctx == nil || deps.Gate == nil || deps.Journal == nil {
		return nil, domainlifecycle.Invalid
	}
	if ctx.Err() != nil {
		return nil, domainlifecycle.Cancelled
	}
	if (deps.Browser != nil && (deps.Results == nil || deps.Codec == nil)) || (deps.Results != nil && deps.ResultBytesLimit < 1) {
		return nil, domainlifecycle.Invalid
	}
	queue, err := turn.NewQueue(scope.ProfileID, scope.BackendGeneration)
	if err != nil {
		return nil, err
	}
	head, err := deps.Journal.OpenFresh(ctx, scope)
	if err != nil || head == nil || head.Scope != scope || head.Revision != 0 {
		return nil, domainlifecycle.Unsettled
	}
	if ctx.Err() != nil {
		return nil, domainlifecycle.Cancelled
	}
	return &Capability{scope: scope, root: head.Root, deps: deps, queue: queue, handles: make(map[string]*handle), usedVerifications: make(map[string]bool), providerOwners: make(map[string]turn.TurnBinding)}, nil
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
		return domainlifecycle.Frozen
	}
	return nil
}

func (s *Capability) settlementAvailable(ctx context.Context) error {
	if ctx.Err() != nil {
		return domainlifecycle.Cancelled
	}
	if s.unknown || s.revision == math.MaxUint64 || s.fence == math.MaxUint64 {
		s.unknown = true
		return domainlifecycle.Unsettled
	}
	if s.pending != nil || s.retiring {
		return domainlifecycle.Busy
	}
	if s.retired != nil {
		return domainlifecycle.Frozen
	}
	return nil
}

func (s *Capability) intentDigest(binding turn.TurnBinding, target conversation.Target, prompt string) (string, error) {
	if s.deps.IntentDigests == nil || s.deps.Codec == nil {
		return "", domainlifecycle.Unavailable
	}
	bytes, err := s.deps.Codec.TurnIntent(binding, target, prompt)
	if err != nil {
		return "", domainlifecycle.Invalid
	}
	digest, err := s.deps.IntentDigests.Digest(bytes)
	if err != nil {
		return "", domainlifecycle.Invalid
	}
	return digest, nil
}
